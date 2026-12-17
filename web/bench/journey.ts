// Drives the production web build through one fixed user journey in
// Chromium and records what it costs: requests and bytes on the wire,
// main-thread time, memory, and the waits a person feels (first paint, first
// video frame, seeks). server/bench/journey.sh starts the server and calls
// this; see server/bench/README.md.
import { createHash } from "node:crypto"
import {
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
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
/** How long the pointer rests on a card in the hover step. */
const HOVER_MS = 3000
/**
 * Bumped whenever a step changes what it does. Runs of different journeys
 * do not compare.
 */
const WORKLOAD = 2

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
  /** Facts that are not numbers, such as which file the player chose. */
  info: Record<string, string>
}

interface StepResult {
  name: string
  /** Median of the runs. */
  metrics: Metrics
  samples: Record<string, number[]>
  info: Record<string, string[]>
}

/** What has to match for two runs to be comparable. */
interface Fingerprint {
  workload: number
  network: typeof NETWORK
  viewport: typeof VIEWPORT
  /** Hash of seed.json: the rows and media the journey sees. */
  seed: string
}

interface JourneyResults extends Fingerprint {
  label: string
  generatedAt: string
  runs: number
  /** The commit and web build measured, and the browser that measured. */
  revision: string
  webBuild: string
  browser: string
  steps: StepResult[]
}

interface SeedData {
  showcase_clip_ids: string[]
}

interface ScrubResult {
  frames: number
  seeks: number
  dragMs: number
  lagSeconds: number
  settleMs: number
}

declare global {
  interface Window {
    __benchLcp?: number
    __benchFirstFrame?: Promise<number>
    __benchScrub?: Promise<ScrubResult>
    __benchScroller?: Element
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
 *
 * This is the page's view. One request of the page can be several HTTP
 * exchanges underneath (a revalidation, then the ranges the cache lacks);
 * their bytes are all in the figures here, their number is not. The server's
 * access log gives that number: see accessCounts.
 */
class Recorder {
  private readonly steps: Traffic[] = [emptyTraffic()]
  private readonly requests = new Map<
    string,
    {
      kind: Kind
      counted: number
      /** Bytes charged so far, by step. */
      shares: Map<number, number>
      pending: boolean
      cached: boolean
    }
  >()
  private lastActivity = Date.now()

  constructor(cdp: CDPSession) {
    cdp.on("Network.requestWillBeSent", (event) => {
      if (!event.request.url.startsWith("http")) return
      const known = this.requests.get(event.requestId)
      if (known) {
        // A redirect reuses the id: the hop before this one was answered.
        if (event.redirectResponse && !known.cached) {
          this.current[known.kind].requests++
          this.add(event.requestId, event.redirectResponse.encodedDataLength)
        }
        return
      }
      const kind = classify(event.request.url, event.type ?? "Other")
      if (kind !== "media") this.lastActivity = Date.now()
      this.requests.set(event.requestId, {
        kind,
        counted: 0,
        shares: new Map(),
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
      this.current[request.kind].requests++
      this.add(event.requestId, event.response.encodedDataLength)
    })
    cdp.on("Network.dataReceived", (event) => {
      this.add(event.requestId, event.encodedDataLength)
    })
    cdp.on("Network.loadingFinished", (event) => {
      const request = this.requests.get(event.requestId)
      if (!request) return
      this.settle(event.requestId, event.encodedDataLength)
      request.pending = false
    })
    cdp.on("Network.loadingFailed", (event) => {
      const request = this.requests.get(event.requestId)
      if (request) request.pending = false
    })
  }

  private get current(): Traffic {
    return this.steps[this.steps.length - 1]
  }

  private add(requestId: string, bytes: number) {
    const request = this.requests.get(requestId)
    if (!request || request.cached || bytes === 0) return
    const step = this.steps.length - 1
    request.counted += bytes
    request.shares.set(step, (request.shares.get(step) ?? 0) + bytes)
    this.steps[step][request.kind].bytes += bytes
    // A playing video receives bytes for as long as it plays.
    if (request.kind !== "media") this.lastActivity = Date.now()
  }

  /**
   * The total a finished request reports is authoritative. More than was
   * counted arrived just now. Less means the chunks carried a cached body
   * (a revalidated response), and those bytes go back to the steps that
   * were charged for them, latest first.
   */
  private settle(requestId: string, total: number) {
    const request = this.requests.get(requestId)
    if (!request || request.cached) return
    let excess = request.counted - total
    if (excess <= 0) {
      this.add(requestId, -excess)
      return
    }
    for (const step of [...request.shares.keys()].sort((a, b) => b - a)) {
      const back = Math.min(request.shares.get(step) ?? 0, excess)
      request.shares.set(step, (request.shares.get(step) ?? 0) - back)
      this.steps[step][request.kind].bytes -= back
      excess -= back
      if (excess === 0) break
    }
    request.counted = total
  }

  /** Ends the current step and returns its index. */
  next(): number {
    this.steps.push(emptyTraffic())
    return this.steps.length - 2
  }

  /** A step's traffic. Final once every request that touched it has ended. */
  traffic(step: number): Traffic {
    return this.steps[step]
  }

  /**
   * Resolves once nothing but video is in flight and nothing but video has
   * moved for quietMs. A playing video keeps its response open.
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

/** One line of the server's access log. */
interface Access {
  /** When the server started on the request, in epoch milliseconds. */
  started: number
  path: string
  status: number
}

/** The access log lines written after byte `offset`. */
function readAccessLog(path: string, offset: number): Access[] {
  const out: Access[] = []
  const text = readFileSync(path).subarray(offset).toString("utf8")
  for (const line of text.split("\n")) {
    if (!line.includes('"scope":"http"')) continue
    const entry: { ts?: string; msg?: string } = JSON.parse(line)
    const match = /^[A-Z]+ (\S+) (\d{3}) (\d+)ms$/.exec(entry.msg ?? "")
    if (!match || !entry.ts) continue
    // The line is written when the response ends; it carries the duration.
    out.push({
      started: Date.parse(entry.ts) - Number(match[3]),
      path: match[1],
      status: Number(match[2]),
    })
  }
  return out
}

/**
 * HTTP exchanges the server answered, by the step that started them:
 * boundaries[i] is where step i begins. Unlike the page's request count
 * this includes every revalidation and every range request of a video.
 */
function accessCounts(log: Access[], boundaries: number[]): Metrics[] {
  const out = boundaries.map(() => ({
    http_requests: 0,
    http_media_requests: 0,
    http_not_modified: 0,
  }))
  for (const access of log) {
    const step = boundaries.findLastIndex((start) => access.started >= start)
    if (step < 0) continue
    out[step].http_requests++
    if (/\/media\/(source|renditions\/)/.test(access.path))
      out[step].http_media_requests++
    if (access.status === 304) out[step].http_not_modified++
  }
  return out
}

/** Main-thread seconds and heap, read from the renderer. */
async function rendererMetrics(cdp: CDPSession, collect: boolean) {
  if (collect) await cdp.send("HeapProfiler.collectGarbage")
  const { metrics } = await cdp.send("Performance.getMetrics")
  const value = (name: string) =>
    metrics.find((metric) => metric.name === name)?.value ?? 0
  return {
    // Every task the main thread ran, whatever it was doing.
    taskSeconds: value("TaskDuration"),
    scriptSeconds: value("ScriptDuration"),
    layoutSeconds: value("LayoutDuration") + value("RecalcStyleDuration"),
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
 * Starts the clock for the next video in the viewer. The clock runs from
 * the next click, as the page sees it, so the automation that leads up to
 * the click is not in the figure. The promise resolves with the
 * milliseconds until a frame of a video other than the current one is on
 * screen.
 */
function armFirstFrame() {
  const viewer = () =>
    [...document.querySelectorAll("video")].find(
      (video) =>
        video.closest('[role="dialog"]') &&
        video.getBoundingClientRect().width > 0,
    )
  const previous = viewer()?.currentSrc ?? ""
  window.__benchFirstFrame = new Promise((resolve, reject) => {
    const timeout = setTimeout(
      () => reject(new Error("no first frame within 20 s of the click")),
      20_000,
    )
    const onClick = () => {
      const started = performance.now()
      const wait = () => {
        const video = viewer()
        if (!video || !video.currentSrc || video.currentSrc === previous) {
          requestAnimationFrame(wait)
          return
        }
        video.requestVideoFrameCallback(() => {
          clearTimeout(timeout)
          resolve(performance.now() - started)
        })
      }
      wait()
    }
    document.addEventListener("click", onClick, { capture: true, once: true })
  })
}

/**
 * Pauses, then times each seek until the frame at its target is on screen.
 * A seek that shows no such frame fails the journey.
 */
async function timeSeeks(fractions: number[]): Promise<number[]> {
  const video = [...document.querySelectorAll("video")].find((candidate) =>
    candidate.closest('[role="dialog"]'),
  )
  if (!video) throw new Error("no video to seek")
  video.pause()
  await new Promise((resolve) => setTimeout(resolve, 250))
  const out: number[] = []
  for (const fraction of fractions) {
    const target = video.duration * fraction
    out.push(
      await new Promise<number>((resolve, reject) => {
        const started = performance.now()
        const timeout = setTimeout(
          () =>
            reject(
              new Error(`the seek to ${target.toFixed(1)} s showed no frame`),
            ),
          15_000,
        )
        // Paused, frames arrive for seeks only. Wait for the one asked for.
        const onFrame = (_now: number, frame: VideoFrameCallbackMetadata) => {
          if (Math.abs(frame.mediaTime - target) > 0.25) {
            video.requestVideoFrameCallback(onFrame)
            return
          }
          clearTimeout(timeout)
          resolve(performance.now() - started)
        }
        video.requestVideoFrameCallback(onFrame)
        video.currentTime = target
      }),
    )
    await new Promise((resolve) => setTimeout(resolve, 150))
  }
  return out
}

/**
 * Watches one drag of the timeline, from the pointer going down to the
 * picture settling after the release:
 *
 * - frames: distinct frames shown while the pointer was down;
 * - lagSeconds: how far the frame on screen was from the spot under the
 *   pointer, averaged over the drag (less is a picture that follows);
 * - settleMs: release until the frame at the released position is shown.
 */
function armScrub() {
  const video = [...document.querySelectorAll("video")].find((candidate) =>
    candidate.closest('[role="dialog"]'),
  )
  const slider = [
    ...document.querySelectorAll('[role="dialog"] [role="slider"]'),
  ].find((candidate) => candidate.getBoundingClientRect().width > 100)
  if (!video || !slider) throw new Error("no video timeline to scrub")
  window.__benchScrub = new Promise((resolve, reject) => {
    const frames = new Set<number>()
    let shown = video.currentTime
    let target = video.currentTime
    let seeks = 0
    let downAt = 0
    let upAt = 0
    let lag = 0
    let lastTick = 0
    const done = new AbortController()
    const options = { capture: true, signal: done.signal }

    const onFrame = (_now: number, frame: VideoFrameCallbackMetadata) => {
      if (done.signal.aborted) return
      shown = frame.mediaTime
      if (downAt && !upAt) frames.add(frame.mediaTime)
      video.requestVideoFrameCallback(onFrame)
    }
    video.requestVideoFrameCallback(onFrame)
    video.addEventListener("seeked", () => downAt && !upAt && seeks++, options)

    const aim = (event: PointerEvent) => {
      const box = slider.getBoundingClientRect()
      const fraction = (event.clientX - box.left) / box.width
      target = Math.min(Math.max(fraction, 0), 1) * video.duration
    }
    const tick = (now: number) => {
      if (done.signal.aborted) return
      if (downAt && !upAt) {
        lag += Math.abs(shown - target) * (now - lastTick)
      } else if (upAt && !video.seeking && Math.abs(shown - target) <= 0.5) {
        done.abort()
        resolve({
          frames: frames.size,
          seeks,
          dragMs: upAt - downAt,
          lagSeconds: lag / (upAt - downAt),
          settleMs: now - upAt,
        })
        return
      } else if (upAt && now - upAt > 15_000) {
        done.abort()
        reject(new Error("the picture did not settle after the drag"))
        return
      }
      lastTick = now
      requestAnimationFrame(tick)
    }
    addEventListener(
      "pointerdown",
      (event) => {
        aim(event)
        downAt = lastTick = performance.now()
        requestAnimationFrame(tick)
      },
      { ...options, once: true },
    )
    addEventListener(
      "pointermove",
      (event) => downAt && !upAt && aim(event),
      options,
    )
    addEventListener("pointerup", () => (upAt = performance.now()), {
      ...options,
      once: true,
    })
  })
}

/** What the viewer's video is playing and how far it got. */
function videoState() {
  const video = [...document.querySelectorAll("video")].find((candidate) =>
    candidate.closest('[role="dialog"]'),
  )
  if (!video) return null
  let buffered = 0
  for (let i = 0; i < video.buffered.length; i++)
    buffered += video.buffered.end(i) - video.buffered.start(i)
  return {
    height: video.videoHeight,
    bufferedSeconds: buffered,
    playedSeconds: video.currentTime,
    // "source", or "renditions/720p".
    file: new URL(video.currentSrc).pathname.split("/media/")[1] ?? "",
  }
}

/** How far a preview outside the viewer has played, or -1 without one. */
function previewState() {
  const video = [...document.querySelectorAll("video")].find(
    (candidate) => !candidate.closest('[role="dialog"]'),
  )
  return video ? video.currentTime : -1
}

/**
 * Finds what scrolls the feed (the document, or a box inside the layout)
 * and returns a point at its right edge, clear of the cards, for the wheel.
 */
function findScroller() {
  let scroller = document.scrollingElement ?? document.documentElement
  let room = scroller.scrollHeight - scroller.clientHeight
  for (const element of document.querySelectorAll("*")) {
    const overflow = getComputedStyle(element).overflowY
    if (overflow !== "auto" && overflow !== "scroll") continue
    if (element.scrollHeight - element.clientHeight > room) {
      scroller = element
      room = element.scrollHeight - element.clientHeight
    }
  }
  window.__benchScroller = scroller
  const box =
    scroller === document.scrollingElement
      ? { right: innerWidth, top: 0, bottom: innerHeight }
      : scroller.getBoundingClientRect()
  return { x: box.right - 6, y: (box.top + box.bottom) / 2 }
}

function median(values: number[]): number {
  const sorted = [...values].sort((a, b) => a - b)
  const middle = Math.floor(sorted.length / 2)
  return sorted.length % 2
    ? sorted[middle]
    : (sorted[middle - 1] + sorted[middle]) / 2
}

/** One journey's steps, and the browser that took it. */
interface Visit {
  steps: StepSample[]
  browser: string
}

async function journey(
  baseUrl: string,
  clipIds: string[],
  serverLog: string | undefined,
): Promise<Visit> {
  // A fresh profile on disk, so the HTTP cache starts empty and then
  // behaves as it does for a person. The cache of an incognito context
  // lives in memory and is small enough for one video to evict the rest.
  const profile = mkdtempSync(join(tmpdir(), "alloy-journey-"))
  const executablePath = process.env.CHROMIUM_PATH
  const logOffset = serverLog ? statSync(serverLog).size : 0
  const context = await chromium.launchPersistentContext(profile, {
    viewport: VIEWPORT,
    locale: "en-US",
    colorScheme: "dark",
    ...(executablePath ? { executablePath } : { channel: "chrome" }),
  })
  let driven: Awaited<ReturnType<typeof drive>>
  try {
    driven = await drive(context, baseUrl, clipIds)
  } finally {
    await context.close()
    rmSync(profile, { recursive: true, force: true })
  }
  if (serverLog) {
    // Closing the browser ends the responses still open; let them log.
    await new Promise((resolve) => setTimeout(resolve, 300))
    const counts = accessCounts(
      readAccessLog(serverLog, logOffset),
      driven.boundaries,
    )
    driven.steps.forEach((step, index) =>
      Object.assign(step.metrics, counts[index]),
    )
  }
  return {
    steps: driven.steps,
    browser: context.browser()?.version() ?? "",
  }
}

async function drive(
  context: BrowserContext,
  baseUrl: string,
  clipIds: string[],
) {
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
  const closed: { sample: StepSample; step: number }[] = []
  /** Where each step begins, on the clock the server's log uses. */
  const boundaries = [Date.now()]
  let mark = await rendererMetrics(cdp, false)

  /** Closes a step: its traffic, main-thread time and memory. */
  const finish = async (
    name: string,
    timings: Metrics,
    info: Record<string, string> = {},
  ) => {
    // The step ends here. Collecting garbage for the heap figure takes
    // time that belongs to no step.
    const busy = await rendererMetrics(cdp, false)
    const step = recorder.next()
    const settled = await rendererMetrics(cdp, true)
    closed.push({
      step,
      sample: {
        name,
        info,
        metrics: {
          ...timings,
          main_thread_ms: round((busy.taskSeconds - mark.taskSeconds) * 1000),
          script_ms: round((busy.scriptSeconds - mark.scriptSeconds) * 1000),
          layout_ms: round((busy.layoutSeconds - mark.layoutSeconds) * 1000),
          heap_mb: Math.round(settled.heapBytes / 104_857.6) / 10,
          dom_nodes: settled.nodes,
        },
      },
    })
    mark = settled
    boundaries.push(Date.now())
  }

  const loadFeed = async (name: string) => {
    await page.goto(`${baseUrl}/`, { waitUntil: "commit" })
    // The renderer's counters start over with each document.
    mark = { ...mark, taskSeconds: 0, scriptSeconds: 0, layoutSeconds: 0 }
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

  const dialog = page.getByRole("dialog")
  const card = (clipId: string) =>
    page.locator(`a[href$="/clips/${clipId}"]`).first()
  /** Somewhere the pointer does nothing: over no card and no control. */
  const parkPointer = () => page.mouse.move(2, 2)

  /** Opens a clip and watches it. Returns what there is to report. */
  const watchClip = async (name: string, open: () => Promise<void>) => {
    await page.evaluate(armFirstFrame)
    await open()
    const firstFrame = await page.evaluate(() => window.__benchFirstFrame)
    await page.waitForTimeout(WATCH_MS)
    const state = await page.evaluate(videoState)
    if (!state || state.playedSeconds < 1)
      throw new Error(`${name}: the video did not play`)
    return {
      timings: {
        first_frame_ms: round(firstFrame ?? 0),
        video_height: state.height,
        buffered_s: Math.round(state.bufferedSeconds * 10) / 10,
        played_s: Math.round(state.playedSeconds * 10) / 10,
      },
      info: { file: state.file },
    }
  }

  /** Closes the viewer from the keyboard, with the pointer out of the way. */
  const closeViewer = async () => {
    await parkPointer()
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "hidden" })
    await page.waitForTimeout(1000)
    await recorder.idle()
  }

  await loadFeed("cold_feed")

  const opened = await watchClip("open_clip", () => card(clipIds[0]).click())
  await finish("open_clip", opened.timings, opened.info)

  const seeks = await page.evaluate(timeSeeks, SEEKS)
  // The player renders one timeline per layout; drag the one on screen.
  const timeline = dialog
    .getByRole("slider", { name: "Seek" })
    .filter({ visible: true })
    .first()
  const box = await timeline.boundingBox()
  if (!box) throw new Error("the seek slider is not on screen")
  const y = box.y + box.height / 2
  const moves = 30
  await page.evaluate(armScrub)
  await page.mouse.move(box.x + box.width * 0.05, y)
  await page.mouse.down()
  for (let i = 1; i <= moves; i++) {
    await page.mouse.move(box.x + box.width * (0.05 + (0.9 * i) / moves), y)
    await page.waitForTimeout(40)
  }
  await page.mouse.up()
  const scrub = await page.evaluate(() => window.__benchScrub)
  if (!scrub) throw new Error("the drag was not observed")
  await finish("scrub", {
    seek_median_ms: round(median(seeks)),
    seek_max_ms: round(Math.max(...seeks)),
    drag_ms: round(scrub.dragMs),
    drag_frames_shown: scrub.frames,
    drag_seeks_completed: scrub.seeks,
    drag_lag_s: Math.round(scrub.lagSeconds * 100) / 100,
    drag_settle_ms: round(scrub.settleMs),
  })

  const next = await watchClip("next_clip", () =>
    dialog.getByRole("button", { name: "Next clip" }).click(),
  )
  await finish("next_clip", next.timings, next.info)

  await closeViewer()
  await finish("close_clip", {})

  // Rest the pointer on a card that has not been opened, the way a person
  // pauses over one: approach it, stop, and leave again.
  const hovered = await card(clipIds[2]).boundingBox()
  if (!hovered) throw new Error("the card to hover is not on screen")
  const hoverX = hovered.x + hovered.width / 2
  const hoverY = hovered.y + hovered.height / 2
  for (let i = 5; i >= 0; i--) {
    await page.mouse.move(hoverX - i * 12, hoverY - i * 6)
    await page.waitForTimeout(30)
  }
  await page.waitForTimeout(HOVER_MS)
  const previewed = await page.evaluate(previewState)
  await parkPointer()
  await page.waitForTimeout(1000)
  await recorder.idle()
  await finish("hover_card", {
    preview_played_s: Math.round(Math.max(previewed, 0) * 10) / 10,
  })

  await loadFeed("warm_feed")

  // The second clip again: watched for five seconds before and never
  // scrubbed, so what the cache holds of it is the same in every run.
  const reopened = await watchClip("reopen_clip", () =>
    card(clipIds[1]).click(),
  )
  await closeViewer()
  const edge = await page.evaluate(findScroller)
  await page.mouse.move(edge.x, edge.y)
  await finish("reopen_clip", reopened.timings, reopened.info)

  // Six screens further down: the next pages of the list and their cards.
  for (let i = 0; i < 12; i++) {
    await page.mouse.wheel(0, VIEWPORT.height / 2)
    await page.waitForTimeout(150)
  }
  await recorder.idle()
  await finish("scroll_feed", {
    scrolled_px: round(
      await page.evaluate(() => window.__benchScroller?.scrollTop ?? 0),
    ),
  })

  // Every request has ended or is about to be cut off with the browser, so
  // the traffic of each step is final.
  const steps = closed.map(({ sample, step }) => ({
    ...sample,
    metrics: {
      ...sample.metrics,
      ...trafficMetrics(recorder.traffic(step)),
    },
  }))
  return { steps, boundaries }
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

/**
 * The postmaster's reaped children plus every backend still running, or
 * null when backends kept exiting while they were being added up.
 */
function postgresCpuMs(postmaster: number): number | null {
  for (let attempt = 0; attempt < 5; attempt++) {
    const reaped = processCpuMs(postmaster, true)[0]
    let live = 0
    for (const entry of readdirSync("/proc")) {
      if (!/^\d+$/.test(entry)) continue
      try {
        const [cpu, parent] = processCpuMs(Number(entry), false)
        if (parent === postmaster) live += cpu
      } catch {
        // The process exited between the listing and the read.
      }
    }
    // A backend reaped meanwhile is in neither sum, or in both.
    if (processCpuMs(postmaster, true)[0] === reaped) return reaped + live
  }
  return null
}

function summarize(runs: StepSample[][]): StepResult[] {
  return runs[0].map((step, index) => {
    const samples: Record<string, number[]> = {}
    const metrics: Metrics = {}
    for (const name of Object.keys(step.metrics)) {
      samples[name] = runs.map((run) => run[index].metrics[name])
      metrics[name] = Math.round(median(samples[name]) * 10) / 10
    }
    const info: Record<string, string[]> = {}
    for (const name of Object.keys(step.info))
      info[name] = runs.map((run) => run[index].info[name])
    return { name: step.name, metrics, samples, info }
  })
}

function table(results: JourneyResults): string {
  const lines: string[] = []
  for (const step of results.steps) {
    const cells = Object.entries(step.metrics)
      .filter(([name, value]) => !/_(requests|kb)$/.test(name) || value > 0)
      .map(([name, value]) => `${name} ${value}`)
    for (const [name, values] of Object.entries(step.info))
      cells.push(`${name} ${[...new Set(values)].join("|")}`)
    lines.push(`${step.name.padEnd(12)} ${cells.join("  ")}`)
  }
  return lines.join("\n")
}

function fingerprint(results: JourneyResults): string {
  const { workload, network, viewport, seed }: Fingerprint = results
  return JSON.stringify({ workload, network, viewport, seed })
}

function compare(beforePath: string, afterPath: string): string {
  const before: JourneyResults = JSON.parse(readFileSync(beforePath, "utf8"))
  const after: JourneyResults = JSON.parse(readFileSync(afterPath, "utf8"))
  if (fingerprint(before) !== fingerprint(after))
    throw new Error(
      `the runs are not comparable:\n  ${before.label}: ${fingerprint(before)}\n  ${after.label}: ${fingerprint(after)}`,
    )
  const lines = [
    `### ${before.label} vs ${after.label}`,
    "",
    `${before.label}: ${before.revision}, web build ${before.webBuild}, ${before.browser}, ${before.runs} runs`,
    `${after.label}: ${after.revision}, web build ${after.webBuild}, ${after.browser}, ${after.runs} runs`,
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
    for (const [name, left] of Object.entries(step.info)) {
      const right = other.info[name] ?? []
      const show = (values: string[]) => [...new Set(values)].join(", ")
      lines.push(
        `| ${step.name} | ${name} | ${show(left)} | ${show(right)} | |`,
      )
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
      runs: { type: "string", default: "5" },
      pid: { type: "string", default: "0" },
      "postgres-pid": { type: "string", default: "0" },
      "server-log": { type: "string" },
      revision: { type: "string", default: "" },
      "web-build": { type: "string", default: "" },
    },
  })
  const baseUrl = values["base-url"]?.replace(/\/$/, "")
  if (!values.label || !baseUrl || !values.storage || !values.out)
    throw new Error("run needs --label, --base-url, --storage and --out")
  const runs = Number(values.runs)
  if (!Number.isInteger(runs) || runs < 1)
    throw new Error("--runs must be a positive integer")
  const seedText = readFileSync(`${values.storage}/seed.json`, "utf8")
  const seed: SeedData = JSON.parse(seedText)
  const clipIds = seed.showcase_clip_ids ?? []
  if (clipIds.length < 3)
    throw new Error(
      "seed.json has fewer than three showcase clips; re-run seed",
    )

  const serverPid = Number(values.pid)
  const postgresPid = Number(values["postgres-pid"])

  const all: StepSample[][] = []
  let browser = ""
  for (let i = 0; i < runs; i++) {
    const serverStart = serverPid > 0 ? processCpuMs(serverPid, false)[0] : null
    const databaseStart = postgresPid > 0 ? postgresCpuMs(postgresPid) : null
    const visit = await journey(baseUrl, clipIds, values["server-log"])
    browser = visit.browser
    // What one visitor's whole journey takes from the machine serving it.
    // A figure that could not be read is left out, not reported as zero.
    const cost: Metrics = {}
    if (serverStart !== null)
      cost.server_cpu_ms = processCpuMs(serverPid, false)[0] - serverStart
    const databaseEnd = postgresPid > 0 ? postgresCpuMs(postgresPid) : null
    if (databaseStart !== null && databaseEnd !== null)
      cost.database_cpu_ms = databaseEnd - databaseStart
    all.push([...visit.steps, { name: "server", metrics: cost, info: {} }])
    process.stdout.write(`journey ${i + 1}/${runs} done\n`)
  }

  const results: JourneyResults = {
    label: values.label,
    generatedAt: new Date().toISOString(),
    runs,
    workload: WORKLOAD,
    network: NETWORK,
    viewport: VIEWPORT,
    seed: createHash("sha256").update(seedText).digest("hex").slice(0, 12),
    revision: values.revision,
    webBuild: values["web-build"],
    browser,
    steps: summarize(all),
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
    "usage:\n  node bench/journey.ts run --label <name> --base-url <url> --storage <dir> --out <file> [--runs 5] [--pid <pid>] [--postgres-pid <pid>] [--server-log <file>] [--revision <text>] [--web-build <text>]\n  node bench/journey.ts compare before.json after.json\n",
  )
  process.exit(2)
}
