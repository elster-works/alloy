// Drives the production web build through one fixed user journey in
// Chromium and records what it costs: requests and bytes on the wire,
// main-thread time, memory, and the waits a person feels (first paint, first
// video frame, seeks). server/bench/journey.sh starts the server and calls
// this; see server/bench/README.md.
import {
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { parseArgs } from "node:util"

import {
  chromium,
  type BrowserContext,
  type CDPSession,
} from "@playwright/test"

/**
 * A home cable or good mobile connection. Round trips and megabytes both
 * show up in the timings, which they would not on loopback.
 */
const NETWORK = { latencyMs: 40, downloadMbit: 25, uploadMbit: 10 }
const VIEWPORT = { width: 1440, height: 900 }
/** How long the journey watches a clip after its first frame. */
const WATCH_MS = 5000
/** Seek targets as fractions of the duration: far, back, and near jumps. */
const SEEKS = [0.9, 0.15, 0.6, 0.35, 0.8, 0.5]

interface Tally {
  requests: number
  bytes: number
}

/** Requests and bytes of one step, by what was fetched. */
interface Traffic {
  document: Tally
  script: Tally
  style: Tally
  font: Tally
  image: Tally
  api: Tally
  media: Tally
  other: Tally
}
type Kind = keyof Traffic
const KINDS: readonly Kind[] = [
  "document",
  "script",
  "style",
  "font",
  "image",
  "api",
  "media",
  "other",
]

type Metrics = Record<string, number>

interface StepSample {
  name: string
  metrics: Metrics
}

interface StepResult {
  name: string
  /** Median of the runs. */
  metrics: Metrics
  samples: Record<string, number[]>
}

interface JourneyResults {
  label: string
  generatedAt: string
  runs: number
  network: typeof NETWORK
  viewport: typeof VIEWPORT
  steps: StepResult[]
}

interface SeedData {
  showcase_clip_ids: string[]
}

declare global {
  interface Window {
    __benchLcp?: number
    __benchFirstFrame?: Promise<number>
  }
}

function emptyTraffic(): Traffic {
  return {
    document: { requests: 0, bytes: 0 },
    script: { requests: 0, bytes: 0 },
    style: { requests: 0, bytes: 0 },
    font: { requests: 0, bytes: 0 },
    image: { requests: 0, bytes: 0 },
    api: { requests: 0, bytes: 0 },
    media: { requests: 0, bytes: 0 },
    other: { requests: 0, bytes: 0 },
  }
}

function classify(url: string, resourceType: string): Kind {
  const path = new URL(url).pathname
  if (resourceType === "Document") return "document"
  if (resourceType === "Media") return "media"
  if (resourceType === "Image" || path.endsWith("/media/thumbnail"))
    return "image"
  if (path.startsWith("/api/")) return "api"
  if (resourceType === "Script") return "script"
  if (resourceType === "Stylesheet") return "style"
  if (resourceType === "Font") return "font"
  return "other"
}

/**
 * Attributes network traffic to the step during which the bytes arrived. A
 * video response outlives the step that started it, so bytes are counted as
 * they come in rather than when the request ends.
 */
class Recorder {
  private traffic = emptyTraffic()
  private readonly requests = new Map<
    string,
    { kind: Kind; counted: number; pending: boolean; cached: boolean }
  >()
  private lastActivity = Date.now()

  constructor(cdp: CDPSession) {
    cdp.on("Network.requestWillBeSent", (event) => {
      if (!event.request.url.startsWith("http")) return
      this.lastActivity = Date.now()
      // A redirect reuses the id; the first hop already holds the entry.
      if (this.requests.has(event.requestId)) return
      this.requests.set(event.requestId, {
        kind: classify(event.request.url, event.type ?? "Other"),
        counted: 0,
        pending: true,
        cached: false,
      })
    })
    // Memory-cache hits replay the stored response, sizes included.
    cdp.on("Network.requestServedFromCache", (event) => {
      const request = this.requests.get(event.requestId)
      if (request) request.cached = true
    })
    cdp.on("Network.responseReceived", (event) => {
      const request = this.requests.get(event.requestId)
      if (!request) return
      // Answers from the HTTP cache cost nothing on the wire.
      if (event.response.fromDiskCache || event.response.fromPrefetchCache)
        request.cached = true
      if (request.cached) return
      this.traffic[request.kind].requests++
      this.add(event.requestId, event.response.encodedDataLength)
    })
    cdp.on("Network.dataReceived", (event) => {
      this.add(event.requestId, event.encodedDataLength)
    })
    cdp.on("Network.loadingFinished", (event) => {
      const request = this.requests.get(event.requestId)
      if (!request) return
      // The final figure is authoritative. It is below the chunk total for
      // a revalidated response, whose chunks carry the cached body.
      this.add(event.requestId, event.encodedDataLength - request.counted)
      request.pending = false
    })
    cdp.on("Network.loadingFailed", (event) => {
      const request = this.requests.get(event.requestId)
      if (request) request.pending = false
    })
  }

  private add(requestId: string, bytes: number) {
    const request = this.requests.get(requestId)
    if (!request || request.cached || bytes === 0) return
    request.counted += bytes
    this.traffic[request.kind].bytes += bytes
    this.lastActivity = Date.now()
  }

  /** Returns the traffic since the last call and starts a new step. */
  take(): Traffic {
    const out = this.traffic
    this.traffic = emptyTraffic()
    return out
  }

  /**
   * Resolves once nothing but video is in flight and nothing has moved for
   * quietMs. A playing video keeps its response open, so it never counts.
   */
  async idle(quietMs = 500, timeoutMs = 30_000) {
    const deadline = Date.now() + timeoutMs
    while (Date.now() < deadline) {
      const busy = [...this.requests.values()].some(
        (request) => request.pending && request.kind !== "media",
      )
      if (!busy && Date.now() - this.lastActivity >= quietMs) return
      await new Promise((resolve) => setTimeout(resolve, 50))
    }
    throw new Error("network did not go idle")
  }
}

/** Main-thread seconds and heap, read from the renderer. */
async function rendererMetrics(cdp: CDPSession, collect: boolean) {
  if (collect) await cdp.send("HeapProfiler.collectGarbage")
  const { metrics } = await cdp.send("Performance.getMetrics")
  const value = (name: string) =>
    metrics.find((metric) => metric.name === name)?.value ?? 0
  return {
    cpuSeconds:
      value("ScriptDuration") +
      value("LayoutDuration") +
      value("RecalcStyleDuration"),
    heapBytes: value("JSHeapUsedSize"),
    nodes: value("Nodes"),
  }
}

const kb = (bytes: number) => Math.round(bytes / 102.4) / 10
const round = (value: number) => Math.round(value)

function trafficMetrics(traffic: Traffic) {
  let requests = 0
  let bytes = 0
  const byKind: [string, number][] = []
  for (const kind of KINDS) {
    requests += traffic[kind].requests
    bytes += traffic[kind].bytes
    byKind.push(
      [`${kind}_requests`, traffic[kind].requests],
      [`${kind}_kb`, kb(traffic[kind].bytes)],
    )
  }
  return Object.fromEntries([
    ["requests", requests],
    ["wire_kb", kb(bytes)],
    ...byKind,
  ])
}

/**
 * Resolves, with the time since navigation start, once the thumbnails on
 * the first screen have loaded.
 */
function firstScreenReady(): Promise<number> {
  return new Promise((resolve) => {
    const check = () => {
      const thumbnails = [...document.querySelectorAll("img")].filter((img) => {
        if (!img.currentSrc.includes("/media/thumbnail")) return false
        const box = img.getBoundingClientRect()
        return box.bottom > 0 && box.top < innerHeight && box.width > 0
      })
      if (
        thumbnails.length >= 4 &&
        thumbnails.every((img) => img.complete && img.naturalWidth > 0)
      )
        resolve(performance.now())
      else requestAnimationFrame(check)
    }
    check()
  })
}

/**
 * Starts the clock for the next video: the promise resolves with the
 * milliseconds until a frame of a video other than the current one is on
 * screen.
 */
function armFirstFrame() {
  const previous = document.querySelector("video")?.currentSrc ?? ""
  const started = performance.now()
  window.__benchFirstFrame = new Promise((resolve) => {
    const wait = () => {
      const video = document.querySelector("video")
      if (!video || !video.currentSrc || video.currentSrc === previous) {
        requestAnimationFrame(wait)
        return
      }
      video.requestVideoFrameCallback(() =>
        resolve(performance.now() - started),
      )
    }
    wait()
  })
}

/** Pauses, then times each seek until its frame is on screen. */
async function timeSeeks(fractions: number[]): Promise<number[]> {
  const video = document.querySelector("video")
  if (!video) throw new Error("no video to seek")
  video.pause()
  await new Promise((resolve) => setTimeout(resolve, 250))
  const out: number[] = []
  for (const fraction of fractions) {
    out.push(
      await new Promise<number>((resolve) => {
        const started = performance.now()
        const timeout = setTimeout(() => resolve(15_000), 15_000)
        // Paused, the next presented frame is the one the seek lands on.
        video.requestVideoFrameCallback(() => {
          clearTimeout(timeout)
          resolve(performance.now() - started)
        })
        video.currentTime = video.duration * fraction
      }),
    )
    await new Promise((resolve) => setTimeout(resolve, 150))
  }
  return out
}

/** Counts the frames and completed seeks a drag across the timeline shows. */
function watchScrub(durationMs: number): Promise<[number, number]> {
  const video = document.querySelector("video")
  if (!video) throw new Error("no video to scrub")
  return new Promise((resolve) => {
    let frames = 0
    let seeks = 0
    let running = true
    const onFrame = () => {
      if (!running) return
      frames++
      video.requestVideoFrameCallback(onFrame)
    }
    const onSeeked = () => seeks++
    video.requestVideoFrameCallback(onFrame)
    video.addEventListener("seeked", onSeeked)
    setTimeout(() => {
      running = false
      video.removeEventListener("seeked", onSeeked)
      resolve([frames, seeks])
    }, durationMs)
  })
}

function videoState() {
  const video = document.querySelector("video")
  if (!video) return { height: 0, bufferedSeconds: 0 }
  let buffered = 0
  for (let i = 0; i < video.buffered.length; i++)
    buffered += video.buffered.end(i) - video.buffered.start(i)
  return { height: video.videoHeight, bufferedSeconds: buffered }
}

function median(values: number[]): number {
  const sorted = [...values].sort((a, b) => a - b)
  const middle = Math.floor(sorted.length / 2)
  return sorted.length % 2
    ? sorted[middle]
    : (sorted[middle - 1] + sorted[middle]) / 2
}

async function journey(baseUrl: string, clipId: string) {
  // A fresh profile on disk, so the HTTP cache starts empty and then
  // behaves as it does for a person. The cache of an incognito context
  // lives in memory and is small enough for one video to evict the rest.
  const profile = mkdtempSync(join(tmpdir(), "alloy-journey-"))
  const executablePath = process.env.CHROMIUM_PATH
  const context = await chromium.launchPersistentContext(profile, {
    viewport: VIEWPORT,
    locale: "en-US",
    colorScheme: "dark",
    ...(executablePath ? { executablePath } : { channel: "chrome" }),
  })
  try {
    return await drive(context, baseUrl, clipId)
  } finally {
    await context.close()
    rmSync(profile, { recursive: true, force: true })
  }
}

async function drive(context: BrowserContext, baseUrl: string, clipId: string) {
  await context.addInitScript(() => {
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) window.__benchLcp = entry.startTime
    }).observe({ type: "largest-contentful-paint", buffered: true })
  })
  const page = context.pages()[0] ?? (await context.newPage())
  const cdp = await context.newCDPSession(page)
  await cdp.send("Network.enable")
  await cdp.send("Performance.enable")
  await cdp.send("Network.emulateNetworkConditions", {
    offline: false,
    latency: NETWORK.latencyMs,
    downloadThroughput: (NETWORK.downloadMbit * 1_000_000) / 8,
    uploadThroughput: (NETWORK.uploadMbit * 1_000_000) / 8,
  })
  const recorder = new Recorder(cdp)
  const samples: StepSample[] = []
  let cpuMark = (await rendererMetrics(cdp, false)).cpuSeconds

  /** Closes a step: its traffic, main-thread time and memory. */
  const finish = async (name: string, timings: Metrics) => {
    const renderer = await rendererMetrics(cdp, true)
    samples.push({
      name,
      metrics: {
        ...timings,
        main_thread_ms: round((renderer.cpuSeconds - cpuMark) * 1000),
        heap_mb: Math.round(renderer.heapBytes / 104_857.6) / 10,
        dom_nodes: renderer.nodes,
        ...trafficMetrics(recorder.take()),
      },
    })
    cpuMark = renderer.cpuSeconds
  }

  const loadFeed = async (name: string) => {
    await page.goto(`${baseUrl}/`, { waitUntil: "commit" })
    // The renderer's counters start over with each document.
    cpuMark = 0
    const ready = await page.evaluate(firstScreenReady)
    await recorder.idle()
    const paint = await page.evaluate(() => ({
      fcp:
        performance.getEntriesByName("first-contentful-paint")[0]?.startTime ??
        0,
      lcp: window.__benchLcp ?? 0,
    }))
    await finish(name, {
      first_contentful_paint_ms: round(paint.fcp),
      largest_contentful_paint_ms: round(paint.lcp),
      first_screen_ready_ms: round(ready),
    })
  }

  const openClip = async (name: string, open: () => Promise<void>) => {
    await page.evaluate(armFirstFrame)
    await open()
    const firstFrame = await page.evaluate(() => window.__benchFirstFrame)
    await page.waitForTimeout(WATCH_MS)
    const state = await page.evaluate(videoState)
    await finish(name, {
      first_frame_ms: round(firstFrame ?? 0),
      video_height: state.height,
      buffered_s: Math.round(state.bufferedSeconds * 10) / 10,
    })
  }

  const card = page.locator(`a[href$="/clips/${clipId}"]`).first()
  const dialog = page.getByRole("dialog")

  await loadFeed("cold_feed")
  await openClip("open_clip", () => card.click())

  const seeks = await page.evaluate(timeSeeks, SEEKS)
  // The player renders one timeline per layout; drag the one on screen.
  const timeline = dialog
    .getByRole("slider", { name: "Seek" })
    .filter({ visible: true })
    .first()
  const box = await timeline.boundingBox()
  if (!box) throw new Error("the seek slider is not on screen")
  const y = box.y + box.height / 2
  const steps = 30
  const scrub = page.evaluate(watchScrub, steps * 40 + 400)
  await page.mouse.move(box.x + box.width * 0.05, y)
  await page.mouse.down()
  for (let i = 1; i <= steps; i++) {
    await page.mouse.move(box.x + box.width * (0.05 + (0.9 * i) / steps), y)
    await page.waitForTimeout(40)
  }
  await page.mouse.up()
  const [frames, completed] = await scrub
  await finish("scrub", {
    seek_median_ms: round(median(seeks)),
    seek_max_ms: round(Math.max(...seeks)),
    drag_frames_shown: frames,
    drag_seeks_completed: completed,
  })

  await openClip("next_clip", () =>
    dialog.getByRole("button", { name: "Next clip" }).click(),
  )

  await dialog.getByRole("button", { name: "Close", exact: true }).click()
  await dialog.waitFor({ state: "hidden" })
  await page.waitForTimeout(1500)
  await recorder.idle()
  await finish("close_clip", {})

  await loadFeed("warm_feed")
  await openClip("reopen_clip", () => card.click())
  await dialog.getByRole("button", { name: "Close", exact: true }).click()
  await dialog.waitFor({ state: "hidden" })
  await recorder.idle()
  recorder.take()
  cpuMark = (await rendererMetrics(cdp, false)).cpuSeconds

  // Three screens further down: the next pages of the list and their cards.
  for (let i = 0; i < 12; i++) {
    await page.mouse.wheel(0, VIEWPORT.height / 2)
    await page.waitForTimeout(150)
  }
  await recorder.idle()
  await finish("scroll_feed", {})
  return samples
}

/** User plus system time of a process, in milliseconds. */
function processCpuMs(pid: number, withChildren: boolean): [number, number] {
  const stat = readFileSync(`/proc/${pid}/stat`, "utf8")
  const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ")
  const ticks = fields
    .slice(11, withChildren ? 15 : 13)
    .reduce((sum, field) => sum + Number(field), 0)
  return [ticks * 10, Number(fields[1])]
}

/** The postmaster's reaped children plus every backend still running. */
function postgresCpuMs(postmaster: number): number {
  let total = processCpuMs(postmaster, true)[0]
  for (const entry of readdirSync("/proc")) {
    if (!/^\d+$/.test(entry)) continue
    try {
      const [cpu, parent] = processCpuMs(Number(entry), false)
      if (parent === postmaster) total += cpu
    } catch {
      // The process exited between the listing and the read.
    }
  }
  return total
}

function summarize(runs: StepSample[][]): StepResult[] {
  return runs[0].map((step, index) => {
    const samples: Record<string, number[]> = {}
    const metrics: Metrics = {}
    for (const name of Object.keys(step.metrics)) {
      samples[name] = runs.map((run) => run[index].metrics[name])
      metrics[name] = Math.round(median(samples[name]) * 10) / 10
    }
    return { name: step.name, metrics, samples }
  })
}

function table(results: JourneyResults): string {
  const lines: string[] = []
  for (const step of results.steps) {
    const cells = Object.entries(step.metrics)
      .filter(([name, value]) => !/_(requests|kb)$/.test(name) || value > 0)
      .map(([name, value]) => `${name} ${value}`)
    lines.push(`${step.name.padEnd(12)} ${cells.join("  ")}`)
  }
  return lines.join("\n")
}

function compare(beforePath: string, afterPath: string): string {
  const before: JourneyResults = JSON.parse(readFileSync(beforePath, "utf8"))
  const after: JourneyResults = JSON.parse(readFileSync(afterPath, "utf8"))
  const lines = [
    `### ${before.label} vs ${after.label}`,
    "",
    `| step | metric | ${before.label} | ${after.label} | ${after.label}/${before.label} |`,
    "|---|---|---:|---:|---:|",
  ]
  for (const step of before.steps) {
    const other = after.steps.find((candidate) => candidate.name === step.name)
    if (!other) continue
    for (const [name, left] of Object.entries(step.metrics)) {
      const right = other.metrics[name]
      if (right === undefined || (left === 0 && right === 0)) continue
      const ratio = left === 0 ? "-" : `${(right / left).toFixed(2)}x`
      lines.push(`| ${step.name} | ${name} | ${left} | ${right} | ${ratio} |`)
    }
  }
  return lines.join("\n")
}

async function run(args: string[]) {
  const { values } = parseArgs({
    args,
    options: {
      label: { type: "string" },
      "base-url": { type: "string" },
      storage: { type: "string" },
      out: { type: "string" },
      runs: { type: "string", default: "3" },
      pid: { type: "string", default: "0" },
      "postgres-pid": { type: "string", default: "0" },
    },
  })
  const baseUrl = values["base-url"]?.replace(/\/$/, "")
  if (!values.label || !baseUrl || !values.storage || !values.out)
    throw new Error("run needs --label, --base-url, --storage and --out")
  const runs = Number(values.runs)
  if (!Number.isInteger(runs) || runs < 1)
    throw new Error("--runs must be a positive integer")
  const seed: SeedData = JSON.parse(
    readFileSync(`${values.storage}/seed.json`, "utf8"),
  )
  const clipId = seed.showcase_clip_ids?.[0]
  if (typeof clipId !== "string")
    throw new Error("seed.json has no showcase clips; re-run seed")

  const serverPid = Number(values.pid)
  const postgresPid = Number(values["postgres-pid"])
  const serverCpu = () =>
    serverPid > 0 ? processCpuMs(serverPid, false)[0] : 0
  const databaseCpu = () => (postgresPid > 0 ? postgresCpuMs(postgresPid) : 0)

  const all: StepSample[][] = []
  const serverStart = serverCpu()
  const databaseStart = databaseCpu()
  for (let i = 0; i < runs; i++) {
    all.push(await journey(baseUrl, clipId))
    process.stdout.write(`journey ${i + 1}/${runs} done\n`)
  }

  const steps = summarize(all)
  // What one visitor's whole journey takes from the machine serving it.
  steps.push({
    name: "server",
    metrics: {
      server_cpu_ms: round((serverCpu() - serverStart) / runs),
      database_cpu_ms: round((databaseCpu() - databaseStart) / runs),
    },
    samples: {},
  })
  const results: JourneyResults = {
    label: values.label,
    generatedAt: new Date().toISOString(),
    runs,
    network: NETWORK,
    viewport: VIEWPORT,
    steps,
  }
  writeFileSync(values.out, `${JSON.stringify(results, null, 2)}\n`)
  process.stdout.write(`wrote ${values.out}\n\n${table(results)}\n`)
}

const [command, ...rest] = process.argv.slice(2)
if (command === "run") {
  await run(rest)
} else if (command === "compare" && rest.length === 2) {
  process.stdout.write(`${compare(rest[0], rest[1])}\n`)
} else {
  process.stderr.write(
    "usage:\n  node bench/journey.ts run --label <name> --base-url <url> --storage <dir> --out <file> [--runs 3] [--pid <pid>] [--postgres-pid <pid>]\n  node bench/journey.ts compare before.json after.json\n",
  )
  process.exit(2)
}
