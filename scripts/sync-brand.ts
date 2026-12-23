// Verify or refresh the checked-in assets listed in brand.json.
import assert from "node:assert/strict"
import { createHash, randomUUID } from "node:crypto"
import {
  lstatSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs"
import { dirname, join } from "node:path"
import { parseArgs } from "node:util"

const commit = /^[a-f0-9]{40}$/
const hash = (data: Buffer) => createHash("sha256").update(data).digest("hex")

type Json = null | boolean | number | string | Json[] | { [key: string]: Json }

function isRecord(value: Json): value is { [key: string]: Json } {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function validatePath(path: unknown): asserts path is string {
  assert(
    typeof path === "string" &&
      !path.includes("\\") &&
      path.split("/").every((part) => part && part !== "." && part !== ".."),
    `Invalid relative asset path: ${JSON.stringify(path)}`,
  )
}

function loadConfig(path: string) {
  const config: Json = JSON.parse(readFileSync(path, "utf8"))
  assert(isRecord(config), "Invalid brand config")
  const { repo, ref, files } = config
  assert(
    typeof repo === "string" && /^[\w.-]+\/[\w.-]+$/.test(repo),
    "Invalid brand repo",
  )
  assert(
    typeof ref === "string" && commit.test(ref),
    "Expected a pinned commit SHA",
  )
  assert(isRecord(files) && Object.keys(files).length, "Missing brand files")
  const entries = Object.entries(files).map(([destination, entry]) => {
    validatePath(destination)
    assert(isRecord(entry), `Invalid entry for ${destination}`)
    const { source, sha256 } = entry
    validatePath(source)
    assert(
      typeof sha256 === "string" && /^[a-f0-9]{64}$/.test(sha256),
      `Invalid sha256 for ${destination}`,
    )
    let local = dirname(path)
    for (const part of destination.split("/")) {
      local = join(local, part)
      assert(
        !lstatSync(local, { throwIfNoEntry: false })?.isSymbolicLink(),
        `Unexpected symlink in ${destination}`,
      )
    }
    return { destination, local, source, sha256 }
  })
  return { repo, ref, entries }
}

function writeAtomic(path: string, data: Buffer | string) {
  mkdirSync(dirname(path), { recursive: true })
  const tmp = path + "." + randomUUID()
  try {
    writeFileSync(tmp, data, { flag: "wx" })
    renameSync(tmp, path)
  } finally {
    rmSync(tmp, { force: true })
  }
}

async function download(url: string, headers: Record<string, string> = {}) {
  const response = await fetch(url, {
    headers,
    signal: AbortSignal.timeout(30000),
  })
  if (!response.ok) throw new Error(`HTTP ${response.status} fetching ${url}`)
  return Buffer.from(await response.arrayBuffer())
}

async function resolveRef(repo: string, ref: string) {
  if (commit.test(ref)) return ref
  const token = process.env.GH_TOKEN || process.env.GITHUB_TOKEN
  const data = await download(
    `https://api.github.com/repos/${repo}/commits/${encodeURIComponent(ref)}`,
    token ? { Authorization: `Bearer ${token}` } : {},
  )
  const result: Json = JSON.parse(data.toString())
  assert(
    isRecord(result) &&
      typeof result.sha === "string" &&
      commit.test(result.sha),
    `Cannot resolve ${repo}@${ref}`,
  )
  return result.sha
}

async function loadAssets(
  repo: string,
  ref: string,
  sources: string[],
  directory?: string,
) {
  async function read(path: string) {
    if (directory) return readFileSync(join(directory, path))
    const encoded = path.split("/").map(encodeURIComponent).join("/")
    return download(
      `https://raw.githubusercontent.com/${repo}/${ref}/${encoded}`,
    )
  }
  const manifest: Json = JSON.parse((await read("manifest.json")).toString())
  assert(
    isRecord(manifest) && isRecord(manifest.files),
    "Invalid brand manifest",
  )
  const files = manifest.files
  return Promise.all(
    sources.map(async (source) => {
      const meta = files[source]
      assert(isRecord(meta), `Missing ${source} in brand manifest`)
      const data = await read(source)
      assert(
        data.length === meta.bytes && hash(data) === meta.sha256,
        `Brand manifest integrity check failed for ${source}`,
      )
      return data
    }),
  )
}

async function main() {
  const { values, positionals } = parseArgs({
    options: {
      config: { type: "string", default: "brand.json" },
      check: { type: "boolean" },
      sync: { type: "boolean" },
      update: { type: "boolean" },
      offline: { type: "boolean" },
      "source-dir": { type: "string" },
      "action-dir": { type: "string" },
      "action-ref": { type: "string" },
      help: { type: "boolean", short: "h" },
    },
    allowPositionals: true,
  })
  const usage =
    "Usage: node scripts/sync-brand.ts [--check [--offline] | --sync | --update [REF]] [--config FILE] [--source-dir DIR]"
  if (values.help) {
    console.log(usage)
    console.log(
      "Check pinned assets by default, restore them with --sync, or update the pin with --update (default REF: main).",
    )
    return
  }
  const writing = values.sync || values.update
  if (
    [values.check, values.sync, values.update].filter(Boolean).length > 1 ||
    positionals.length > (values.update ? 1 : 0) ||
    (writing && values.offline)
  ) {
    console.error(usage)
    process.exitCode = 2
    return
  }
  const path = realpathSync(values.config)
  const { repo, ref, entries } = loadConfig(path)
  const target = values.update
    ? await resolveRef(repo, positionals[0] ?? "main")
    : ref
  const action =
    !writing &&
    repo === "elster-works/alloy-brand" &&
    values["action-ref"] === ref
  const directory =
    values["source-dir"] ?? (action ? values["action-dir"] : undefined)
  // Verify every asset against the upstream manifest before writing any file.
  const assets = values.offline
    ? undefined
    : await loadAssets(
        repo,
        target,
        entries.map((entry) => entry.source),
        directory,
      )
  const problems: string[] = []
  let changed = 0
  for (const [index, entry] of entries.entries()) {
    const { local, destination, sha256 } = entry
    const data = assets?.[index]
    const expected = data ? hash(data) : sha256
    const actual = statSync(local, { throwIfNoEntry: false })?.isFile()
      ? hash(readFileSync(local))
      : undefined
    if (writing && data) {
      if (actual !== expected) {
        writeAtomic(local, data)
        changed++
      }
      entry.sha256 = expected
    } else {
      if (sha256 !== expected)
        problems.push(`${destination}: brand.json hash differs from upstream`)
      if (actual !== expected)
        problems.push(
          `${destination}: ${actual ? "local hash mismatch" : "file missing"}`,
        )
    }
  }
  if (writing) {
    const files = Object.fromEntries(
      entries.map(({ destination, source, sha256 }) => [
        destination,
        { source, sha256 },
      ]),
    )
    writeAtomic(
      path,
      JSON.stringify({ repo, ref: target, files }, null, 2) + "\n",
    )
    console.log(
      `Synced ${repo}@${target.slice(0, 12)} (${changed} files updated).`,
    )
  } else if (problems.length) {
    console.error(problems.join("\n"))
    console.error(
      "Run node scripts/sync-brand.ts --sync to restore pinned brand assets.",
    )
    process.exitCode = 1
  } else {
    console.log(
      `OK: ${entries.length} brand files match ${repo}@${ref.slice(0, 12)}${values.offline ? " (offline)" : ""}.`,
    )
  }
}

try {
  await main()
} catch (error) {
  console.error(error instanceof Error ? error.message : error)
  process.exitCode = 1
}
