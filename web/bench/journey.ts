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
const WORKLOAD = 4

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

/** How far a step's bytes are from confirmed, in bytes. */
interface Doubt {
  /** Moved in or out when a request reported its total. */
  corrected: number
  /** Charged by requests that never reported one. */
  unsettled: number
}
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
  /** Hash of seed.json: the rows the journey sees. */
  seed: string
  /** Hash of the seeded media files, from `bench fingerprint`. */
  media: string
  /** The browser's version: another Chromium loads and caches differently. */
  browser: string
}

interface JourneyResults extends Fingerprint {
  label: string
  generatedAt: string
  runs: number
  /** The commit and web build measured. */
  revision: string
  webBuild: string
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

/** Which clip's first frame to time, and what starts the clock. */
interface FrameClock {
  clipId: string
  from: "click" | "navigation"
}

interface FirstFrame {
  /** Click, or the start of the navigation, until the frame was on screen. */
  ms: number
  /** The frame's position in the video. */
  mediaTime: number
  /** Frames the video had shown by then; 1 is the first. */
  presentedFrames: number
}

declare global {
  interface Window {
    __benchLcp?: number
    __benchFirstFrame?: Promise<FirstFrame>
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
 * The figures are what Chromium's DevTools protocol reports as received from
 * the network, not a capture of the wire. A response replayed from the
 * memory cache is free. One from the HTTP cache costs what its revalidation
 * and the ranges the cache lacked took, and nothing when it needed neither.
 * A request counts once it has received bytes.
 *
 * This is the page's view. One request of the page can be several HTTP
 * exchanges underneath (a revalidation, then the ranges the cache lacks);
 * their bytes are all in the figures here, their number is not. The server's
 * access log gives that number: see accessCounts.
 */
class Recorder {
  private readonly steps: Traffic[] = [emptyTraffic()]
  /** Bytes moved into or out of each step when a request's total came in. */
  private readonly corrected: number[] = [0]
  private readonly requests = new Map<
    string,
    {
      kind: Kind
      counted: number
      /** Bytes charged so far, by step. */
      shares: Map<number, number>
      /** The step charged with the request, once it has received bytes. */
      countedIn: number | null
      pending: boolean
      /** The request ended and reported its total. */
      settled: boolean
      replayed: boolean
    }
  >()
  private lastActivity = Date.now()

  constructor(cdp: CDPSession) {
    cdp.on("Network.requestWillBeSent", (event) => {
      if (!event.request.url.startsWith("http")) return
      const known = this.requests.get(event.requestId)
      if (known) {
        // A redirect reuses the id: the hop before this one was answered.
        // Its bytes are not part of the total the request reports later.
        const bytes = event.redirectResponse?.encodedDataLength ?? 0
        if (bytes > 0 && !known.replayed) {
          this.current[known.kind].requests++
          this.current[known.kind].bytes += bytes
        }
        return
      }
      const kind = classify(event.request.url, event.type ?? "Other")
      if (kind !== "media") this.lastActivity = Date.now()
      this.requests.set(event.requestId, {
        kind,
        counted: 0,
        shares: new Map(),
        countedIn: null,
        pending: true,
        settled: false,
        replayed: false,
      })
    })
    // Memory-cache hits replay the stored response, sizes included.
    cdp.on("Network.requestServedFromCache", (event) => {
      const request = this.requests.get(event.requestId)
      if (request) request.replayed = true
    })
    cdp.on("Network.responseReceived", (event) => {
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
      request.settled = true
    })
    // A canceled request (a video the page let go of) reports no total. What
    // it was charged stays, and shows as unsettled.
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
    if (!request || request.replayed || bytes <= 0) return
    const step = this.steps.length - 1
    request.counted += bytes
    request.shares.set(step, (request.shares.get(step) ?? 0) + bytes)
    this.steps[step][request.kind].bytes += bytes
    if (request.countedIn === null) {
      request.countedIn = step
      this.steps[step][request.kind].requests++
    }
    // A playing video receives bytes for as long as it plays.
    if (request.kind !== "media") this.lastActivity = Date.now()
  }

  /**
   * The total a finished request reports is authoritative. More than was
   * counted arrived just now. Less means the chunks carried a cached body
   * (a revalidated response), and those bytes go back to the steps that
   * were charged for them, latest first. A request left with nothing was
   * answered by the cache alone and is not counted.
   */
  private settle(requestId: string, total: number) {
    const request = this.requests.get(requestId)
    if (!request || request.replayed) return
    let excess = request.counted - total
    if (excess <= 0) {
      this.corrected[this.steps.length - 1] -= excess
      this.add(requestId, -excess)
      return
    }
    for (const step of [...request.shares.keys()].sort((a, b) => b - a)) {
      const back = Math.min(request.shares.get(step) ?? 0, excess)
      request.shares.set(step, (request.shares.get(step) ?? 0) - back)
      this.steps[step][request.kind].bytes -= back
      this.corrected[step] += back
      excess -= back
      if (excess === 0) break
    }
    request.counted = total
    if (total === 0 && request.countedIn !== null) {
      this.steps[request.countedIn][request.kind].requests--
      request.countedIn = null
    }
  }

  /** Ends the current step and returns its index. */
  next(): number {
    this.steps.push(emptyTraffic())
    this.corrected.push(0)
    return this.steps.length - 2
  }

  /** A step's traffic. Final once every request that touched it has ended. */
  traffic(step: number): Traffic {
    return this.steps[step]
  }

  /**
   * What is not confirmed about a step's bytes. Unsettled requests were
   * canceled, or still open when the browser closed.
   */
  doubt(step: number): Doubt {
    let unsettled = 0
    for (const request of this.requests.values())
      if (!request.settled) unsettled += request.shares.get(step) ?? 0
    return { corrected: this.corrected[step], unsettled }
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

function trafficMetrics(traffic: Traffic, doubt: Doubt) {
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
    ["corrected_kb", kb(doubt.corrected)],
    ["unsettled_kb", kb(doubt.unsettled)],
  ])
}

/**
 * Resolves, with the time since navigation start, once the thumbnails on
 * the first screen have loaded. A feed that never gets there fails the
 * journey with what it did show.
 */
function firstScreenReady(): Promise<number> {
  return new Promise((resolve, reject) => {
    const check = () => {
      const thumbnails = [...document.querySelectorAll("img")].filter((img) => {
        if (!img.currentSrc.includes("/media/thumbnail")) return false
        const box = img.getBoundingClientRect()
        return box.bottom > 0 && box.top < innerHeight && box.width > 0
      })
      const loaded = thumbnails.filter(
        (img) => img.complete && img.naturalWidth > 0,
      )
      if (thumbnails.length >= 4 && loaded.length === thumbnails.length)
        resolve(performance.now())
      else if (performance.now() > 30_000)
        reject(
          new Error(
            `the first screen was not ready after 30 s: ${loaded.length} of ${thumbnails.length} thumbnails in view loaded`,
          ),
        )
      else requestAnimationFrame(check)
    }
    check()
  })
}

/**
 * Starts the clock for the viewer's video of one clip. The clock runs from
 * the next click, as the page sees it, so the automation that leads up to
 * the click is not in the figure. For a page opened on the clip's own
 * address it runs from the start of the navigation, and the function has to
 * run before the page's scripts. The promise resolves once a frame of that
 * clip is on screen in the viewer.
 */
function armFirstFrame({ clipId, from }: FrameClock) {
  /** The viewer's videos that have the clip's media as their source. */
  const candidates = () =>
    [
      ...document.querySelectorAll<HTMLVideoElement>('[role="dialog"] video'),
    ].filter((video) =>
      (video.src || video.currentSrc).includes(`/clips/${clipId}/media/`),
    )
  window.__benchFirstFrame = new Promise((resolve, reject) => {
    const watch = (started: number) => {
      const asked = new Set<HTMLVideoElement>()
      const stop = () => {
        clearTimeout(timeout)
        observer.disconnect()
      }
      const timeout = setTimeout(() => {
        stop()
        reject(new Error(`no first frame within 20 s of the ${from}`))
      }, 20_000)
      // Ask for the frame the moment a video in the viewer has the clip as
      // its source. Asking a frame later could miss the first one.
      const look = () => {
        for (const video of candidates()) {
          if (asked.has(video)) continue
          asked.add(video)
          video.requestVideoFrameCallback((_now, frame) => {
            // The element may have moved on to another clip, or left the
            // viewer, since it was asked. Then this is not the frame.
            asked.delete(video)
            if (!candidates().includes(video)) {
              look()
              return
            }
            stop()
            resolve({
              ms: performance.now() - started,
              mediaTime: frame.mediaTime,
              presentedFrames: frame.presentedFrames,
            })
          })
        }
      }
      const observer = new MutationObserver(look)
      observer.observe(document, {
        subtree: true,
        childList: true,
        attributes: true,
        attributeFilter: ["src"],
      })
      look()
    }
    // The page's clock starts at zero with the navigation.
    if (from === "navigation") watch(0)
    else
      document.addEventListener("click", () => watch(performance.now()), {
        capture: true,
        once: true,
      })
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
 * - settleMs: release until the frame at the released position is shown,
 *   zero when it already was.
 */
function armScrub() {
  const video = [...document.querySelectorAll("video")].find((candidate) =>
    candidate.closest('[role="dialog"]'),
  )
  const slider = [
    ...document.querySelectorAll('[role="dialog"] [role="slider"]'),
  ].find((candidate) => candidate.getBoundingClientRect().width > 100)
  if (!video || !slider) throw new Error("no video timeline to scrub")
  /** A frame this close to the pointer's spot is the one asked for. */
  const tolerance = 0.25
  window.__benchScrub = new Promise((resolve, reject) => {
    const frames = new Set<number>()
    let shown = video.currentTime
    let target = video.currentTime
    let seeks = 0
    let downAt = 0
    let upAt = 0
    // Seconds off the pointer's spot, times the milliseconds it lasted.
    let lag = 0
    let since = 0
    const done = new AbortController()
    const options = { capture: true, signal: done.signal }
    let watchdog = 0
    const watch = (ms: number, message: string) => {
      clearTimeout(watchdog)
      watchdog = window.setTimeout(() => {
        done.abort()
        reject(new Error(message))
      }, ms)
    }
    watch(20_000, "the drag did not start")

    // The distance between picture and pointer changes only when a frame
    // arrives or the pointer moves. Each of those first adds up the stretch
    // that just ended, all on the one clock.
    const flush = () => {
      const now = performance.now()
      if (downAt && !upAt) lag += Math.abs(shown - target) * (now - since)
      since = now
      return now
    }
    const finish = (now: number) => {
      clearTimeout(watchdog)
      done.abort()
      resolve({
        frames: frames.size,
        seeks,
        dragMs: upAt - downAt,
        lagSeconds: lag / (upAt - downAt),
        settleMs: now - upAt,
      })
    }

    const onFrame = (_now: number, frame: VideoFrameCallbackMetadata) => {
      if (done.signal.aborted) return
      const now = flush()
      shown = frame.mediaTime
      if (downAt && !upAt) frames.add(frame.mediaTime)
      if (upAt && Math.abs(shown - target) <= tolerance) {
        finish(now)
        return
      }
      video.requestVideoFrameCallback(onFrame)
    }
    video.requestVideoFrameCallback(onFrame)
    video.addEventListener("seeked", () => downAt && !upAt && seeks++, options)

    const aim = (event: PointerEvent) => {
      const box = slider.getBoundingClientRect()
      const fraction = (event.clientX - box.left) / box.width
      target = Math.min(Math.max(fraction, 0), 1) * video.duration
    }
    addEventListener(
      "pointerdown",
      (event) => {
        aim(event)
        downAt = since = performance.now()
        watch(30_000, "the drag did not end")
      },
      { ...options, once: true },
    )
    addEventListener(
      "pointermove",
      (event) => {
        if (!downAt || upAt) return
        flush()
        aim(event)
      },
      options,
    )
    addEventListener(
      "pointerup",
      (event) => {
        if (!downAt) return
        // The stretch up to the release counts against the old spot; the
        // picture then has to settle on the one released at.
        const now = flush()
        aim(event)
        upAt = now
        if (Math.abs(shown - target) <= tolerance) finish(now)
        else watch(15_000, "the picture did not settle after the drag")
      },
      { ...options, once: true },
    )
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
    // The clip whose media it is.
    clipId: /\/clips\/([^/]+)\/media\//.exec(video.currentSrc)?.[1] ?? "",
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

/** One visit's steps, and the browser that made it. */
interface Visit {
  steps: StepSample[]
  browser: string
  /** The first showcase clip's own address, as its card links to it. */
  clipPath: string
}

/**
 * One visit in a fresh profile. Without `sharedPath` it is the journey
 * through the feed. With it, it is somebody opening that clip's address
 * from a link, having never been here.
 */
async function journey(
  baseUrl: string,
  clipIds: string[],
  serverLog: string | undefined,
  sharedPath?: string,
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
    driven = await drive(context, baseUrl, clipIds, sharedPath)
  } finally {
    await context.close()
    rmSync(profile, { recursive: true, force: true })
  }
  if (serverLog) {
    // Closing the browser ends the responses still open; let them log.
    await new Promise((resolve) => setTimeout(resolve, 300))
    const log = readAccessLog(serverLog, logOffset)
    // A journey makes dozens of requests. None in the log means the log is
    // not this server's, or its lines changed shape.
    if (log.length === 0)
      throw new Error(`no request lines in the server log ${serverLog}`)
    const counts = accessCounts(log, driven.boundaries)
    driven.steps.forEach((step, index) =>
      Object.assign(step.metrics, counts[index]),
    )
  }
  return {
    steps: driven.steps,
    browser: context.browser()?.version() ?? "",
    clipPath: driven.clipPath,
  }
}

async function drive(
  context: BrowserContext,
  baseUrl: string,
  clipIds: string[],
  sharedPath?: string,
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
    // The step ends here, for the page's traffic and the server's log
    // alike. Collecting garbage for the heap figure takes time that belongs
    // to no step.
    const busy = await rendererMetrics(cdp, false)
    const step = recorder.next()
    boundaries.push(Date.now())
    const settled = await rendererMetrics(cdp, true)
    const spent = {
      main_thread_ms: (busy.taskSeconds - mark.taskSeconds) * 1000,
      script_ms: (busy.scriptSeconds - mark.scriptSeconds) * 1000,
      layout_ms: (busy.layoutSeconds - mark.layoutSeconds) * 1000,
    }
    // The counters only grow within a process. One that went backwards was
    // read across a process change nobody accounted for.
    if (Object.values(spent).some((ms) => ms < 0))
      throw new Error(`${name}: a main-thread counter went backwards`)
    closed.push({
      step,
      sample: {
        name,
        info,
        metrics: {
          ...timings,
          main_thread_ms: round(spent.main_thread_ms),
          script_ms: round(spent.script_ms),
          layout_ms: round(spent.layout_ms),
          heap_mb: Math.round(settled.heapBytes / 104_857.6) / 10,
          dom_nodes: settled.nodes,
        },
      },
    })
    mark = settled
  }

  const navigate = async (path: string) => {
    const before = await rendererMetrics(cdp, false)
    await page.goto(`${baseUrl}${path}`, { waitUntil: "commit" })
    const after = await rendererMetrics(cdp, false)
    // A navigation may hand the page to a new renderer process, whose
    // counters start at zero, or keep the process and its counters. Only a
    // counter that went backwards started over.
    if (after.taskSeconds < before.taskSeconds) mark.taskSeconds = 0
    if (after.scriptSeconds < before.scriptSeconds) mark.scriptSeconds = 0
    if (after.layoutSeconds < before.layoutSeconds) mark.layoutSeconds = 0
  }

  /** Paint timings, and the first showcase clip's address from its card. */
  const paint = () =>
    page.evaluate(
      (clipId) => ({
        fcp:
          performance.getEntriesByName("first-contentful-paint")[0]
            ?.startTime ?? 0,
        lcp: window.__benchLcp ?? 0,
        clipPath:
          document
            .querySelector(`a[href$="/clips/${clipId}"]`)
            ?.getAttribute("href") ?? "",
      }),
      clipIds[0],
    )

  /** The steps so far, each with the traffic that is final by now. */
  const collect = () =>
    closed.map(({ sample, step }) => ({
      ...sample,
      metrics: {
        ...sample.metrics,
        ...trafficMetrics(recorder.traffic(step), recorder.doubt(step)),
      },
    }))

  if (sharedPath !== undefined) {
    // A link somebody was sent: the first visit to the app is the clip's
    // own address. No click starts the video, so the browser decides
    // whether it plays; the frame counts either way.
    const clipId = clipIds[0]
    const clock: FrameClock = { clipId, from: "navigation" }
    await context.addInitScript(armFirstFrame, clock)
    await navigate(sharedPath)
    const firstFrame = await page.evaluate(() => window.__benchFirstFrame)
    if (!firstFrame) throw new Error("shared_link: no first frame was timed")
    await page.waitForTimeout(WATCH_MS)
    // Read the video before waiting for the network to go quiet, so it is
    // always five seconds of playback that are reported.
    const state = await page.evaluate(videoState)
    if (!state || state.clipId !== clipId)
      throw new Error(
        `shared_link: the viewer plays ${state?.clipId}, not ${clipId}`,
      )
    await recorder.idle()
    const painted = await paint()
    await finish(
      "shared_link",
      {
        first_contentful_paint_ms: round(painted.fcp),
        first_frame_ms: round(firstFrame.ms),
        first_frame_presented: firstFrame.presentedFrames,
        video_height: state.height,
        buffered_s: Math.round(state.bufferedSeconds * 10) / 10,
        played_s:
          Math.round((state.playedSeconds - firstFrame.mediaTime) * 10) / 10,
      },
      { file: state.file },
    )
    return { steps: collect(), boundaries, clipPath: sharedPath }
  }

  const loadFeed = async (name: string) => {
    await navigate("/")
    const ready = await page.evaluate(firstScreenReady)
    await recorder.idle()
    const painted = await paint()
    await finish(name, {
      first_contentful_paint_ms: round(painted.fcp),
      largest_contentful_paint_ms: round(painted.lcp),
      first_screen_ready_ms: round(ready),
    })
    return painted.clipPath
  }

  const dialog = page.getByRole("dialog")
  const card = (clipId: string) =>
    page.locator(`a[href$="/clips/${clipId}"]`).first()
  /** Somewhere the pointer does nothing: over no card and no control. */
  const parkPointer = () => page.mouse.move(2, 2)

  /**
   * Opens a clip and watches it. Returns what there is to report, all of
   * it about that clip's video.
   */
  const watchClip = async (
    name: string,
    clipId: string,
    open: () => Promise<void>,
  ) => {
    const clock: FrameClock = { clipId, from: "click" }
    await page.evaluate(armFirstFrame, clock)
    await open()
    const firstFrame = await page.evaluate(() => window.__benchFirstFrame)
    if (!firstFrame) throw new Error(`${name}: the first frame was not timed`)
    await page.waitForTimeout(WATCH_MS)
    const state = await page.evaluate(videoState)
    if (state && state.clipId !== clipId)
      throw new Error(
        `${name}: the viewer plays ${state.clipId}, not ${clipId}`,
      )
    // Progress since the first frame: a clip that resumes somewhere has
    // not played what came before.
    const played = state ? state.playedSeconds - firstFrame.mediaTime : 0
    if (!state || played < 1) throw new Error(`${name}: the video did not play`)
    return {
      timings: {
        first_frame_ms: round(firstFrame.ms),
        first_frame_presented: firstFrame.presentedFrames,
        video_height: state.height,
        buffered_s: Math.round(state.bufferedSeconds * 10) / 10,
        played_s: Math.round(played * 10) / 10,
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

  // The address comes with the feed step's own reading of the page, so
  // asking for it adds nothing to the step that follows.
  const clipPath = await loadFeed("cold_feed")
  if (!clipPath.startsWith("/"))
    throw new Error(`the first card links to "${clipPath}", not to a path`)

  const opened = await watchClip("open_clip", clipIds[0], () =>
    card(clipIds[0]).click(),
  )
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

  // The second showcase clip: the reopen step relies on it. Another clip
  // behind Next shows no frame of this one and fails the step.
  const next = await watchClip("next_clip", clipIds[1], () =>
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
  const reopened = await watchClip("reopen_clip", clipIds[1], () =>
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
  return { steps: collect(), boundaries, clipPath }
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
    const steps = runs.map((run) => run[index])
    if (steps.some((other) => other?.name !== step.name))
      throw new Error(`the runs disagree on step ${index} (${step.name})`)
    // A run that could not read a figure leaves it out. The median is over
    // the runs that have it, and samples says how many those were.
    const samples: Record<string, number[]> = {}
    const metrics: Metrics = {}
    for (const name of new Set(steps.flatMap((s) => Object.keys(s.metrics)))) {
      const values = steps
        .map((s) => s.metrics[name])
        .filter((value) => Number.isFinite(value))
      if (values.length === 0) continue
      samples[name] = values
      metrics[name] = Math.round(median(values) * 10) / 10
    }
    const info: Record<string, string[]> = {}
    for (const name of new Set(steps.flatMap((s) => Object.keys(s.info))))
      info[name] = steps.map((s) => s.info[name] ?? "")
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
  const { workload, network, viewport, seed, media, browser }: Fingerprint =
    results
  return JSON.stringify({ workload, network, viewport, seed, media, browser })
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
    `${before.label}: ${before.revision}, web build ${before.webBuild}, ${before.runs} runs`,
    `${after.label}: ${after.revision}, web build ${after.webBuild}, ${after.runs} runs`,
    `Chromium ${before.browser}`,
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
      media: { type: "string", default: "" },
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
    if (browser && visit.browser !== browser)
      throw new Error("the browser changed between journeys")
    browser = visit.browser
    // What one visitor's whole journey takes from the machine serving it.
    // A figure that could not be read, or that went backwards, is left
    // out, not reported as zero.
    const cost: Metrics = {}
    const serverEnd = serverPid > 0 ? processCpuMs(serverPid, false)[0] : null
    if (serverStart !== null && serverEnd !== null && serverEnd >= serverStart)
      cost.server_cpu_ms = serverEnd - serverStart
    const databaseEnd = postgresPid > 0 ? postgresCpuMs(postgresPid) : null
    if (
      databaseStart !== null &&
      databaseEnd !== null &&
      databaseEnd >= databaseStart
    )
      cost.database_cpu_ms = databaseEnd - databaseStart
    // A second visitor, outside the cost figures above so they stay those
    // of one journey: the clip opened from a link, in a profile of its own.
    const shared = await journey(
      baseUrl,
      clipIds,
      values["server-log"],
      visit.clipPath,
    )
    all.push([
      ...visit.steps,
      ...shared.steps,
      { name: "server", metrics: cost, info: {} },
    ])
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
    media: values.media,
    browser,
    revision: values.revision,
    webBuild: values["web-build"],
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
    "usage:\n  node bench/journey.ts run --label <name> --base-url <url> --storage <dir> --out <file> [--runs 5] [--pid <pid>] [--postgres-pid <pid>] [--server-log <file>] [--revision <text>] [--web-build <text>] [--media <hash>]\n  node bench/journey.ts compare before.json after.json\n",
  )
  process.exit(2)
}
