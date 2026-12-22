import assert from "node:assert/strict"
import { spawnSync } from "node:child_process"
import {
  chmodSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs"
import { tmpdir } from "node:os"
import path from "node:path"
import { test } from "node:test"
import { fileURLToPath } from "node:url"

// Runs the script the way the publish workflow does, with stand-ins for `gh`,
// `docker` and `nix` first on the PATH. They answer from state.json and log
// what they were asked to do.

const script = fileURLToPath(new URL("release.mjs", import.meta.url))
const commit = "a".repeat(40)
const otherCommit = "b".repeat(40)
const revisionLabel = "org.opencontainers.image.revision"
const serverImage = "ghcr.io/owner/funkbild:1.2.3"
const classifierImage = "ghcr.io/owner/funkbild-ml:1.2.3"

const standIn = `#!${process.execPath}
const fs = require("node:fs")
const path = require("node:path")
const name = path.basename(process.argv[1])
const args = process.argv.slice(2)
const directory = path.dirname(path.dirname(process.argv[1]))
const state = JSON.parse(fs.readFileSync(path.join(directory, "state.json")))
fs.appendFileSync(
  path.join(directory, "calls"),
  [name, ...args].join(" ") + "\\n",
)
function fail(message) {
  console.error(message)
  process.exit(1)
}
const image = args.at(-1)
if (name === "gh") {
  if (!args.includes("--paginate")) fail("only the first page")
  for (const release of state.releases ?? []) {
    console.log(JSON.stringify(release))
  }
  if (state.lookupError) fail(state.lookupError)
} else if (name === "nix") {
  console.log("/nix/store/" + args[1].slice(2))
} else if (args[0] === "buildx") {
  if (state.registryError) fail(state.registryError)
  if (!(image in state.pushed)) fail("ERROR: " + image + ": not found")
  const Labels = state.pushed[image]
  console.log(JSON.stringify({ os: "linux", config: { Labels } }))
} else if (args[0] === "image") {
  console.log(JSON.stringify(state.built))
}
`

function workspace(t, { version = "1.2.3", tags = [], ...state } = {}) {
  const directory = mkdtempSync(path.join(tmpdir(), "funkbild-release-"))
  t.after(() => rmSync(directory, { recursive: true }))
  const bin = path.join(directory, "bin")
  mkdirSync(bin)
  for (const name of ["gh", "docker", "nix"]) {
    writeFileSync(path.join(bin, name), standIn)
    chmodSync(path.join(bin, name), 0o755)
  }
  writeFileSync(path.join(directory, "calls"), "")
  writeFileSync(
    path.join(directory, "state.json"),
    JSON.stringify({
      pushed: {},
      built: { [revisionLabel]: commit },
      ...state,
    }),
  )
  writeFileSync(
    path.join(directory, "package.json"),
    JSON.stringify({ version }),
  )

  const environment = {
    ...process.env,
    PATH: `${bin}${path.delimiter}${process.env.PATH}`,
    GITHUB_REPOSITORY: "Owner/Funkbild",
    GIT_CONFIG_GLOBAL: "/dev/null",
    GIT_CONFIG_SYSTEM: "/dev/null",
    INPUT_BUMP: "patch",
    INPUT_VERSION: "",
    INPUT_BACKFILL: "false",
  }
  // A git hook that runs the tests would point git at its own repository.
  delete environment.GIT_DIR
  delete environment.GIT_WORK_TREE
  delete environment.GIT_INDEX_FILE
  function git(...args) {
    const result = spawnSync("git", args, { cwd: directory, env: environment })
    assert.equal(result.status, 0, String(result.stderr))
  }
  git("init", "--quiet")
  git("config", "user.name", "test")
  git("config", "user.email", "test@example.invalid")
  git("commit", "--quiet", "--allow-empty", "--message", "release")
  for (const tag of tags) git("tag", tag)

  return {
    run(args, inputs = {}) {
      const result = spawnSync(process.execPath, [script, ...args], {
        cwd: directory,
        encoding: "utf8",
        env: { ...environment, ...inputs },
      })
      const outputs = result.stdout
        .split("\n")
        .filter((line) => line !== "")
        .map((line) => line.split("="))
      return {
        status: result.status,
        stderr: result.stderr,
        outputs: Object.fromEntries(outputs),
      }
    },
    calls(prefix) {
      return readFileSync(path.join(directory, "calls"), "utf8")
        .split("\n")
        .filter((line) => line.startsWith(prefix))
    },
  }
}

const published = (tag) => [tag, false, false]
const candidate = (tag) => [tag, false, true]
const draft = (tag) => [tag, true, false]

function assertPlanned(result, expected) {
  assert.equal(result.status, 0, result.stderr)
  assert.partialDeepStrictEqual(result.outputs, expected)
}

function assertStopped(result, message) {
  assert.equal(result.status, 1, result.stderr)
  assert.match(result.stderr, message)
  assert.deepEqual(result.outputs, {})
}

test("plan bumps a published version", (t) => {
  const { run } = workspace(t, {
    tags: ["v1.2.3"],
    releases: [published("v1.2.3")],
  })
  assertPlanned(run(["plan"]), {
    current: "1.2.3",
    version: "1.2.4",
    tag: "v1.2.4",
    backfill: "false",
    resume: "false",
  })
  assertPlanned(run(["plan"], { INPUT_BUMP: "minor" }), { version: "1.3.0" })
  assertPlanned(run(["plan"], { INPUT_BUMP: "major" }), { version: "2.0.0" })
})

test("plan finishes a release that is a draft or was never published", (t) => {
  const tags = ["v1.2.2", "v1.2.3"]
  const resumed = { version: "1.2.3", resume: "true" }
  for (const releases of [
    [published("v1.2.2")],
    [published("v1.2.2"), draft("v1.2.3")],
  ]) {
    assertPlanned(workspace(t, { tags, releases }).run(["plan"]), resumed)
  }
  const untagged = workspace(t, {
    tags: ["v1.2.2"],
    releases: [published("v1.2.2")],
  })
  assertPlanned(untagged.run(["plan"]), { version: "1.2.3", resume: "false" })
})

test("plan stops when the releases cannot be read", (t) => {
  for (const lookupError of [
    "gh: Service Unavailable (HTTP 503)",
    "gh: Not Found (HTTP 404)",
    "gh: Resource not accessible by integration (HTTP 403)",
    'Get "https://api.github.com/repos/owner/funkbild/releases": dial tcp: i/o timeout',
  ]) {
    // The first page arrived, the one that has v1.2.3 did not.
    const { run } = workspace(t, {
      tags: ["v1.2.3"],
      releases: [published("v1.2.2")],
      lookupError,
    })
    assertStopped(run(["plan"]), /gh api failed/)
    assertStopped(run(["plan"], { INPUT_VERSION: "1.2.3" }), /gh api failed/)
    assertStopped(run(["latest", "1.2.3"]), /gh api failed/)
  }
})

test("plan refuses invalid and published versions", (t) => {
  const { run } = workspace(t, {
    version: "2.0.0-rc.1",
    tags: ["v2.0.0-rc.1"],
    releases: [published("v1.2.3"), candidate("v2.0.0-rc.1")],
  })
  assertStopped(run(["plan"], { INPUT_VERSION: "1.2" }), /must be X\.Y\.Z/)
  assertStopped(
    run(["plan"], { INPUT_VERSION: "1.2.3" }),
    /v1\.2\.3 is already published/,
  )
  assertStopped(run(["plan"]), /Set an exact version/)
  assertPlanned(run(["plan"], { INPUT_VERSION: "2.0.0-rc.2" }), {
    version: "2.0.0-rc.2",
    backfill: "false",
  })
})

test("plan takes an older version only as a backfill", (t) => {
  // Lists are newest first by date, and 1.10.0 is newer than 1.9.0.
  const releases = [
    published("v1.9.0"),
    candidate("v2.0.0-rc.1"),
    draft("v3.0.0"),
    published("v1.10.0"),
  ]
  const { run } = workspace(t, {
    version: "1.10.0",
    tags: ["v1.9.0", "v1.10.0", "v2.0.0-rc.1", "v3.0.0"],
    releases,
  })
  const older = { INPUT_VERSION: "1.9.1" }
  assertStopped(run(["plan"], older), /older than v1\.10\.0.*"backfill"/)
  assertPlanned(run(["plan"], { ...older, INPUT_BACKFILL: "true" }), {
    current: "1.10.0",
    version: "1.9.1",
    backfill: "true",
  })
  assertStopped(
    run(["plan"], { INPUT_VERSION: "1.10.0-rc.2" }),
    /older than v1\.10\.0/,
  )
  assertPlanned(run(["plan"]), { version: "1.10.1", backfill: "false" })
  assertStopped(
    run(["plan"], { INPUT_BACKFILL: "true" }),
    /v1\.10\.1 is no backfill/,
  )
  const first = workspace(t, { version: "1.0.0", releases: [] })
  assertStopped(first.run(["plan"], { INPUT_BACKFILL: "true" }), /no backfill/)
  assertPlanned(first.run(["plan"]), { version: "1.0.0", backfill: "false" })
})

test("plan keeps the candidate on main when it releases an older line", (t) => {
  const { run } = workspace(t, {
    version: "2.0.0-rc.1",
    tags: ["v1.2.3", "v2.0.0-rc.1"],
    releases: [candidate("v2.0.0-rc.1"), published("v1.2.3")],
  })
  const patch = { INPUT_VERSION: "1.2.4" }
  assertStopped(run(["plan"], patch), /older than v2\.0\.0-rc\.1.*"backfill"/)
  assertPlanned(run(["plan"], { ...patch, INPUT_BACKFILL: "true" }), {
    current: "2.0.0-rc.1",
    version: "1.2.4",
    backfill: "true",
  })
  // It is still the newest stable version.
  assertPlanned(run(["latest", "1.2.4"]), { latest: "true" })
})

test("latest is the newest published stable version", (t) => {
  const { run } = workspace(t, {
    releases: [
      published("v1.9.0"),
      published("v1.10.0"),
      candidate("v2.0.0-rc.1"),
      draft("v3.0.0"),
      published("nightly"),
    ],
  })
  for (const [version, expected] of [
    ["1.11.0", "true"],
    // Before its release is published, and when promoting it afterwards.
    ["1.10.1", "true"],
    ["1.10.0", "true"],
    ["1.9.0", "false"],
    ["1.9.1", "false"],
    ["2.0.0-rc.2", "false"],
  ]) {
    assertPlanned(run(["latest", version]), { latest: expected })
  }
  assertPlanned(workspace(t).run(["latest", "1.0.0"]), { latest: "true" })
})

test("push-images builds and pushes both images once", (t) => {
  const { run, calls } = workspace(t)
  const result = run(["push-images", "1.2.3", commit])
  assert.equal(result.status, 0, result.stderr)
  assert.deepEqual(calls("docker push"), [
    `docker push ${serverImage}`,
    `docker push ${classifierImage}`,
  ])
  assert.deepEqual(calls("docker load"), [
    "docker load --input /nix/store/dockerImage",
    "docker load --input /nix/store/mlDockerImage",
  ])
})

test("a retry reuses the images pushed from the release commit", (t) => {
  const labels = { [revisionLabel]: commit }
  const complete = workspace(t, {
    pushed: { [serverImage]: labels, [classifierImage]: labels },
  })
  const reused = complete.run(["push-images", "1.2.3", commit])
  assert.equal(reused.status, 0, reused.stderr)
  assert.deepEqual(complete.calls("nix"), [])
  assert.deepEqual(complete.calls("docker push"), [])

  const half = workspace(t, { pushed: { [serverImage]: labels } })
  const finished = half.run(["push-images", "1.2.3", commit])
  assert.equal(finished.status, 0, finished.stderr)
  assert.deepEqual(half.calls("docker push"), [
    `docker push ${classifierImage}`,
  ])
})

test("images from another or an unknown commit stop the run", (t) => {
  for (const labels of [{ [revisionLabel]: otherCommit }, {}, null]) {
    // The server image is missing, and must stay so.
    const { run, calls } = workspace(t, {
      pushed: { [classifierImage]: labels },
    })
    for (const command of ["check-images", "push-images"]) {
      assertStopped(
        run([command, "1.2.3", commit]),
        /funkbild-ml:1\.2\.3 exists and is from (commit b+|an unknown commit)/,
      )
    }
    assert.deepEqual(calls("nix"), [])
    assert.deepEqual(calls("docker push"), [])
  }
})

test("an image lookup that fails stops the run", (t) => {
  for (const registryError of [
    `ERROR: unexpected status from HEAD request to https://ghcr.io/v2/owner/funkbild/manifests/1.2.3: 403 Forbidden`,
    `ERROR: failed to authorize: failed to fetch oauth token: not found`,
  ]) {
    const { run, calls } = workspace(t, { registryError })
    for (const command of ["check-images", "push-images"]) {
      const result = run([command, "1.2.3", commit])
      assertStopped(result, /docker buildx failed/)
      assert.ok(result.stderr.includes(registryError))
    }
    assert.deepEqual(calls("docker push"), [])
  }
})

test("check-images accepts images that are missing or from the commit", (t) => {
  const { run, calls } = workspace(t, {
    pushed: { [serverImage]: { [revisionLabel]: commit } },
  })
  const result = run(["check-images", "1.2.3", commit])
  assert.equal(result.status, 0, result.stderr)
  assert.deepEqual(calls("nix"), [])
  assert.deepEqual(calls("docker push"), [])
})

test("an image without the release commit is not pushed", (t) => {
  for (const built of [{ [revisionLabel]: otherCommit }, {}, null]) {
    const { run, calls } = workspace(t, { built })
    assertStopped(
      run(["push-images", "1.2.3", commit]),
      /not built from a clean checkout/,
    )
    assert.deepEqual(calls("docker push"), [])
  }
})
