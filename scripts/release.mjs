#!/usr/bin/env node

import { spawnSync } from "node:child_process"
import { readFileSync } from "node:fs"

// The decisions of .github/workflows/publish.yml. Every lookup either gives an
// answer or stops the run, since a release that merely looks unpublished would
// be released again. `plan` and `latest` print step outputs to stdout;
// everything meant for people goes to stderr.

const usage = `Usage:
  release.mjs plan                           choose the version to release
  release.mjs latest VERSION                 whether VERSION is the newest stable release
  release.mjs check-images VERSION COMMIT    stop if VERSION's images are from another commit
  release.mjs push-images VERSION COMMIT     build and push the images that are missing`

const revisionLabel = "org.opencontainers.image.revision"
const versionPattern = /^(\d+)\.(\d+)\.(\d+)(?:-rc\.([1-9]\d*))?$/

class ReleaseError extends Error {}

function parseVersion(version) {
  const match = versionPattern.exec(version)
  if (!match) return null
  const [major, minor, patch, candidate] = match.slice(1)
  // A stable version comes after all of its release candidates.
  return [major, minor, patch, candidate ?? Infinity].map(Number)
}

function compareVersions(left, right) {
  const rightParts = parseVersion(right)
  const differences = parseVersion(left).map((part, index) =>
    part === rightParts[index] ? 0 : part - rightParts[index],
  )
  return differences.find((difference) => difference !== 0) ?? 0
}

function isCandidate(version) {
  return version.includes("-rc.")
}

function output(command, args) {
  const result = spawnSync(command, args, {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
    stdio: ["ignore", "pipe", "inherit"],
  })
  requireSuccess(command, args, result)
  return result.stdout
}

function run(command, args) {
  // To stderr, as stdout is for step outputs.
  requireSuccess(
    command,
    args,
    spawnSync(command, args, { stdio: ["ignore", 2, 2] }),
  )
}

function requireSuccess(command, args, result) {
  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new ReleaseError(
      `${command} ${args[0]} failed (${result.signal ?? `exit ${result.status}`}).`,
    )
  }
}

// The complete list instead of a lookup by tag: a tag missing from a list that
// was read to its end has no release, while a 404 can also mean that the token
// may not see it.
function publishedReleases() {
  return output("gh", [
    "api",
    "--paginate",
    `repos/${process.env.GITHUB_REPOSITORY}/releases?per_page=100`,
    "--jq",
    ".[] | [.tag_name, .draft, .prerelease] | @json",
  ])
    .split("\n")
    .filter((line) => line !== "")
    .map((line) => {
      const [tag, draft, prerelease] = JSON.parse(line)
      return { tag, draft, prerelease }
    })
    .filter((release) => !release.draft)
}

function newestStable(releases) {
  return releases
    .filter((release) => !release.prerelease && release.tag.startsWith("v"))
    .map((release) => release.tag.slice(1))
    .filter((version) => parseVersion(version) && !isCandidate(version))
    .sort(compareVersions)
    .at(-1)
}

function tagExists(tag) {
  const args = ["rev-parse", "--quiet", "--verify", `refs/tags/${tag}`]
  const result = spawnSync("git", args, {
    stdio: ["ignore", "ignore", "inherit"],
  })
  if (result.status === 1) return false
  requireSuccess("git", args, result)
  return true
}

function nextVersion(current, releases, inputs) {
  if (inputs.version) {
    if (!parseVersion(inputs.version)) {
      throw new ReleaseError(
        `Version override must be X.Y.Z or X.Y.Z-rc.N, got: ${inputs.version}`,
      )
    }
    return inputs.version
  }
  // The checked-in version was bumped but never tagged: a previous run failed
  // after its release commit. Release the pending version instead of bumping
  // again.
  if (!tagExists(`v${current}`)) {
    console.error(`Recovering untagged version ${current}.`)
    return current
  }
  // The tag exists but the release never published: a previous run failed
  // after tagging. Finish that release instead of bumping.
  if (!releases.some((release) => release.tag === `v${current}`)) {
    console.error(`Recovering unpublished release v${current}.`)
    return current
  }
  if (isCandidate(current)) {
    throw new ReleaseError(
      "Set an exact version to publish the next RC or the stable release.",
    )
  }
  const [major, minor, patch] = parseVersion(current)
  if (inputs.bump === "major") return `${major + 1}.0.0`
  if (inputs.bump === "minor") return `${major}.${minor + 1}.0`
  return `${major}.${minor}.${patch + 1}`
}

function plan() {
  const current = JSON.parse(readFileSync("package.json", "utf8")).version
  if (!parseVersion(current)) {
    throw new ReleaseError(`Invalid package.json version: ${current}`)
  }
  const releases = publishedReleases()
  const version = nextVersion(current, releases, {
    bump: process.env.INPUT_BUMP,
    version: process.env.INPUT_VERSION,
  })
  const tag = `v${version}`
  if (releases.some((release) => release.tag === tag)) {
    throw new ReleaseError(`Release ${tag} is already published.`)
  }

  // main can be ahead of the stable releases, on a candidate of the next one.
  const newest = newestStable(releases)
  let newer
  if (newest !== undefined && compareVersions(version, newest) < 0) {
    newer = `v${newest}, the newest stable release`
  } else if (compareVersions(version, current) < 0) {
    newer = `v${current}, the version on main`
  }
  const backfill = process.env.INPUT_BACKFILL === "true"
  if (newer && !backfill) {
    throw new ReleaseError(
      `${tag} is older than ${newer}. To release it and leave the version on main alone, dispatch again with "backfill" checked. Unless you push the tag ${tag} first, it is built from main.`,
    )
  }
  if (backfill && !newer) {
    throw new ReleaseError(
      `${tag} is no backfill: main has no newer version than v${current}.`,
    )
  }

  return {
    current,
    version,
    tag,
    backfill,
    // Rebuild a pending release from the exact tagged commit.
    resume: tagExists(tag),
  }
}

// Asked again by each job that moves something to the newest release, so that
// running an old job again cannot move it back.
function latest(version) {
  if (isCandidate(version)) return { latest: false }
  const newest = newestStable(publishedReleases())
  if (newest !== undefined && compareVersions(version, newest) < 0) {
    console.error(`v${newest} stays the latest release.`)
    return { latest: false }
  }
  return { latest: true }
}

function releaseImages(version) {
  const repository = `ghcr.io/${process.env.GITHUB_REPOSITORY.toLowerCase()}`
  return [
    {
      package: "dockerImage",
      local: `funkbild:${version}`,
      pushed: `${repository}:${version}`,
    },
    {
      package: "mlDockerImage",
      local: `funkbild-ml:${version}`,
      pushed: `${repository}-ml:${version}`,
    },
  ]
}

// Whether the registry has the image, built from this commit.
function isPushed(image, commit) {
  const args = [
    "buildx",
    "imagetools",
    "inspect",
    "--format",
    "{{json .Image}}",
    image.pushed,
  ]
  const result = spawnSync("docker", args, {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
  })
  // Anything else, such as a refused login, says nothing about the image.
  if (
    result.status === 1 &&
    result.stderr.trim() === `ERROR: ${image.pushed}: not found`
  ) {
    return false
  }
  if (result.status !== 0) process.stderr.write(result.stderr ?? "")
  requireSuccess("docker", args, result)

  const revision = JSON.parse(result.stdout).config?.Labels?.[revisionLabel]
  if (revision !== commit) {
    throw new ReleaseError(
      `${image.pushed} exists and is from ${revision ? `commit ${revision}` : "an unknown commit"}, not from ${commit}. Published images are never overwritten; release another version.`,
    )
  }
  console.error(`${image.pushed} is already pushed from this commit.`)
  return true
}

function missingImages(version, commit) {
  return releaseImages(version).filter((image) => !isPushed(image, commit))
}

function pushImages(version, commit) {
  const missing = missingImages(version, commit)
  for (const image of missing) {
    const archive = output("nix", [
      "build",
      `.#${image.package}`,
      "--no-link",
      "--print-out-paths",
    ]).trim()
    run("docker", ["load", "--input", archive])
    // Without the label a later run could not tell where the image is from.
    const labels = JSON.parse(
      output("docker", [
        "image",
        "inspect",
        "--format",
        "{{json .Config.Labels}}",
        image.local,
      ]),
    )
    if (labels?.[revisionLabel] !== commit) {
      throw new ReleaseError(
        `${image.local} was not built from a clean checkout of ${commit}: its ${revisionLabel} label is ${labels?.[revisionLabel] ?? "missing"}.`,
      )
    }
  }
  for (const image of missing) {
    run("docker", ["tag", image.local, image.pushed])
    run("docker", ["push", image.pushed])
  }
}

function main([command, version, commit]) {
  switch (command) {
    case "plan":
      return plan()
    case "latest":
      if (version && parseVersion(version)) return latest(version)
      break
    case "check-images":
      if (version && commit) return void missingImages(version, commit)
      break
    case "push-images":
      if (version && commit) return void pushImages(version, commit)
      break
  }
  throw new ReleaseError(usage)
}

try {
  const outputs = main(process.argv.slice(2)) ?? {}
  for (const [name, value] of Object.entries(outputs)) {
    console.log(`${name}=${value}`)
  }
} catch (error) {
  if (!(error instanceof ReleaseError)) throw error
  console.error(error.message)
  process.exitCode = 1
}
