// Range-fetched MSE streamer for card hover previews. Pulls only the initial
// `moov` and ~2 s GOP fragments needed as the preview plays (capped to the
// preview's max duration), instead of letting `<video src>` read ahead through
// the entire file. Falls back cleanly to progressive `<video src>` whenever
// MSE, the codec, or the container layout is unsupported or stalls on startup.

import {
  buildInitSegment,
  buildMediaSegment,
  locateMoov,
  MAX_MOOV_BYTES,
  MAX_SEGMENT_BYTES,
  parseMp4VideoTrack,
  type Mp4Segment,
  type ParsedMp4VideoTrack,
} from "./mp4-fragment"

/**
 * First range request size (320 KiB): fits `ftyp` + `moov` plus the entire
 * first 2 s GOP of a typical 480p rendition in one round trip. Any bytes past
 * segment 0 are retained and reused for segment 1 so nothing is fetched twice.
 */
const INITIAL_FETCH_BYTES = 327_680
/** Minimum and maximum buffer-ahead thresholds (seconds) before fetching the next GOP. */
const MIN_BUFFER_AHEAD_SECONDS = 1.2
const MAX_BUFFER_AHEAD_SECONDS = 2.5
/** Fall back to progressive playback if MSE startup stalls for this long. */
const DEFAULT_STARTUP_TIMEOUT_MS = 3000

export interface PreviewVideoElement {
  src: string
  muted: boolean
  readonly currentTime: number
  readonly buffered: TimeRanges
  disableRemotePlayback: boolean
  play(): Promise<void>
  pause(): void
  load(): void
  removeAttribute(qualifiedName: string): void
  addEventListener(
    type: string,
    listener: EventListenerOrEventListenerObject,
    options?: boolean | AddEventListenerOptions,
  ): void
  removeEventListener(
    type: string,
    listener: EventListenerOrEventListenerObject,
    options?: boolean | EventListenerOptions,
  ): void
}

export interface PreviewStreamOptions {
  video: PreviewVideoElement
  src: string
  /** Optional video-only MIME hint (e.g. `video/mp4; codecs="avc1.64001F"` or `video/webm`). */
  mimeHint?: string
  maxDurationMs: number
  /** Override startup stall watchdog for tests. */
  startupTimeoutMs?: number
  onReady: () => void
  onError: (cause: unknown) => void
}

interface MediaSourceCtor {
  new (): MediaSource
  isTypeSupported(type: string): boolean
}

interface WindowWithManagedMediaSource extends Window {
  ManagedMediaSource?: MediaSourceCtor
}

interface CarrySlice {
  start: number
  bytes: Uint8Array<ArrayBuffer>
}

interface RangeFetchResult {
  bytes: Uint8Array<ArrayBuffer>
  totalSize: number | undefined
  etag: string | null
  elapsedSec: number
}

function resolveMediaSource(): {
  ctor: MediaSourceCtor
  managed: boolean
} | null {
  if (typeof window === "undefined") return null
  if (typeof window.MediaSource === "function") {
    return { ctor: window.MediaSource, managed: false }
  }
  // SAFETY: Safari exposes ManagedMediaSource on Window with MediaSource's interface.
  const managed = (window as WindowWithManagedMediaSource).ManagedMediaSource
  if (typeof managed === "function") {
    return { ctor: managed, managed: true }
  }
  return null
}

function canAttemptMseForHint(
  ctor: MediaSourceCtor,
  mimeHint: string | undefined,
): boolean {
  if (!mimeHint) return true
  const trimmed = mimeHint.trim()
  if (!trimmed) return true
  const base = trimmed.split(";")[0].trim().toLowerCase()
  if (base !== "video/mp4") return false
  if (trimmed.includes("codecs=")) {
    return ctor.isTypeSupported(trimmed)
  }
  return true
}

function parseContentRange(
  header: string | null,
): { start: number; end: number; total: number | undefined } | null {
  if (!header) return null
  const match = /^bytes (\d+)-(\d+)\/(\d+|\*)$/.exec(header.trim())
  if (!match) return null
  const start = Number(match[1])
  const end = Number(match[2])
  const total = match[3] === "*" ? undefined : Number(match[3])
  if (
    !Number.isSafeInteger(start) ||
    !Number.isSafeInteger(end) ||
    end < start ||
    (total !== undefined && !Number.isSafeInteger(total))
  ) {
    return null
  }
  return { start, end, total }
}

function teardownPreviewVideo(video: PreviewVideoElement): void {
  video.removeAttribute("src")
  try {
    video.load()
  } catch {
    // Some mobile browsers throw while tearing down blob-backed media.
  }
}

function bufferedAheadEnd(video: PreviewVideoElement): number {
  const { buffered, currentTime } = video
  for (let i = 0; i < buffered.length; i++) {
    if (
      buffered.start(i) <= currentTime + 0.1 &&
      buffered.end(i) >= currentTime
    ) {
      return buffered.end(i)
    }
  }
  return buffered.length > 0 ? buffered.end(buffered.length - 1) : 0
}

function isAutoplayRejection(cause: unknown): boolean {
  return (
    typeof cause === "object" &&
    cause !== null &&
    "name" in cause &&
    cause.name === "NotAllowedError"
  )
}

function waitForSourceOpen(
  mediaSource: MediaSource,
  signal: AbortSignal,
): Promise<void> {
  if (mediaSource.readyState === "open") return Promise.resolve()
  return new Promise((resolve, reject) => {
    const onOpen = () => {
      cleanup()
      resolve()
    }
    const onClose = () => {
      cleanup()
      reject(new Error("MediaSource closed before opening"))
    }
    const onAbort = () => {
      cleanup()
      reject(signal.reason)
    }
    const cleanup = () => {
      mediaSource.removeEventListener("sourceopen", onOpen)
      mediaSource.removeEventListener("sourceclose", onClose)
      signal.removeEventListener("abort", onAbort)
    }
    if (signal.aborted) {
      onAbort()
      return
    }
    mediaSource.addEventListener("sourceopen", onOpen, { once: true })
    mediaSource.addEventListener("sourceclose", onClose, { once: true })
    signal.addEventListener("abort", onAbort, { once: true })
  })
}

function appendToBuffer(
  sourceBuffer: SourceBuffer,
  chunk: Uint8Array<ArrayBuffer>,
  signal: AbortSignal,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const onEnd = () => {
      cleanup()
      resolve()
    }
    const onError = () => {
      cleanup()
      reject(new Error("SourceBuffer append failed"))
    }
    const onAbort = () => {
      cleanup()
      reject(signal.reason)
    }
    const cleanup = () => {
      sourceBuffer.removeEventListener("updateend", onEnd)
      sourceBuffer.removeEventListener("error", onError)
      sourceBuffer.removeEventListener("abort", onError)
      signal.removeEventListener("abort", onAbort)
    }
    if (signal.aborted) {
      onAbort()
      return
    }
    sourceBuffer.addEventListener("updateend", onEnd, { once: true })
    sourceBuffer.addEventListener("error", onError, { once: true })
    sourceBuffer.addEventListener("abort", onError, { once: true })
    signal.addEventListener("abort", onAbort, { once: true })
    try {
      sourceBuffer.appendBuffer(chunk)
    } catch (cause) {
      cleanup()
      reject(cause)
    }
  })
}

async function cancelBody(response: Response): Promise<void> {
  await response.body?.cancel().catch(() => undefined)
}

async function fetchRange(
  src: string,
  start: number,
  endInclusive: number,
  signal: AbortSignal,
  expectedEtag: string | null,
  allowFullSmall: boolean,
): Promise<RangeFetchResult | null> {
  const startedAt = performance.now()
  const headers = new Headers({
    Range: `bytes=${start}-${endInclusive}`,
  })
  if (start > 0 && expectedEtag) {
    headers.set("If-Range", expectedEtag)
  }
  const response = await fetch(src, {
    headers,
    credentials: "same-origin",
    signal,
  })
  const etag = response.headers.get("etag")
  if (expectedEtag && etag && expectedEtag !== etag) {
    await cancelBody(response)
    return null
  }
  if (response.status === 206) {
    const parsed = parseContentRange(response.headers.get("content-range"))
    if (!parsed || parsed.start !== start || parsed.end > endInclusive) {
      await cancelBody(response)
      return null
    }
    const expectedLen = parsed.end - parsed.start + 1
    if (expectedLen <= 0 || expectedLen > MAX_SEGMENT_BYTES) {
      await cancelBody(response)
      return null
    }
    const lengthHeader = response.headers.get("content-length")
    if (lengthHeader !== null && Number(lengthHeader) !== expectedLen) {
      await cancelBody(response)
      return null
    }
    const bytes = new Uint8Array(await response.arrayBuffer())
    if (bytes.byteLength !== expectedLen) return null
    return {
      bytes,
      totalSize: parsed.total,
      etag,
      elapsedSec: Math.max(0, (performance.now() - startedAt) / 1000),
    }
  }
  if (response.status === 200 && allowFullSmall && start === 0) {
    const lengthHeader = response.headers.get("content-length")
    const contentLength = lengthHeader ? Number(lengthHeader) : Number.NaN
    if (!Number.isFinite(contentLength) || contentLength > MAX_MOOV_BYTES) {
      // Do not pull an unbounded full response into memory when Range was ignored.
      await cancelBody(response)
      return null
    }
    const bytes = new Uint8Array(await response.arrayBuffer())
    return {
      bytes,
      totalSize: bytes.byteLength,
      etag,
      elapsedSec: Math.max(0, (performance.now() - startedAt) / 1000),
    }
  }
  await cancelBody(response)
  return null
}

/**
 * Slices out only the bytes starting from `keepFrom`, dropping earlier data so
 * old `moov` and already-appended GOP bytes can be garbage-collected right away.
 */
function trimCarry(
  bytes: Uint8Array<ArrayBuffer>,
  bytesStart: number,
  keepFrom: number | undefined,
): CarrySlice | null {
  if (keepFrom === undefined) return null
  const bytesEnd = bytesStart + bytes.byteLength
  if (keepFrom >= bytesEnd) return null
  const sliceStart = Math.max(0, keepFrom - bytesStart)
  return {
    start: bytesStart + sliceStart,
    bytes: bytes.slice(sliceStart),
  }
}

/**
 * Starts streaming a hover preview into `video` via MSE, falling back to plain
 * progressive `<video src>` if streaming is unsupported, fails, or stalls
 * before playback starts. Returns an idempotent stop/cleanup callback.
 */
export function startPreviewStream(options: PreviewStreamOptions): () => void {
  const {
    video,
    src,
    mimeHint,
    maxDurationMs,
    startupTimeoutMs = DEFAULT_STARTUP_TIMEOUT_MS,
    onReady,
    onError,
  } = options
  const controller = new AbortController()
  const { signal } = controller

  let stopped = false
  let usingMse = false
  let fellBack = false
  let started = false
  let blobUrl: string | null = null
  let mediaSource: MediaSource | null = null
  let sourceBuffer: SourceBuffer | null = null
  let track: ParsedMp4VideoTrack | null = null
  let carry: CarrySlice | null = null
  let expectedEtag: string | null = null
  let nextSegmentIndex = 0
  let sequenceNumber = 1
  let pumping = false
  let pumpListenersAttached = false
  let startupErrorAttached = false
  let startupTimer: ReturnType<typeof setTimeout> | undefined
  /** Adaptive buffer runway; grows on slow connections to avoid mid-preview stalls. */
  let bufferAheadSeconds = MIN_BUFFER_AHEAD_SECONDS

  const clearStartupTimer = () => {
    if (startupTimer !== undefined) {
      clearTimeout(startupTimer)
      startupTimer = undefined
    }
  }

  const detachStartupError = () => {
    if (!startupErrorAttached) return
    startupErrorAttached = false
    video.removeEventListener("error", onStartupMediaError)
  }

  const detachPumpListeners = () => {
    if (!pumpListenersAttached) return
    pumpListenersAttached = false
    video.removeEventListener("timeupdate", onProgress)
    video.removeEventListener("waiting", onProgress)
  }

  const revokeCurrentBlobUrl = () => {
    if (!blobUrl) return
    const url = blobUrl
    blobUrl = null
    URL.revokeObjectURL(url)
  }

  const releaseMediaSource = () => {
    detachStartupError()
    detachPumpListeners()
    usingMse = false
    mediaSource = null
    sourceBuffer = null
    track = null
    carry = null
    teardownPreviewVideo(video)
    revokeCurrentBlobUrl()
  }

  const stop = () => {
    if (stopped) return
    stopped = true
    clearStartupTimer()
    controller.abort()
    video.pause()
    releaseMediaSource()
  }

  const updateRunway = (elapsedSec: number) => {
    if (!Number.isFinite(elapsedSec) || elapsedSec <= 0) return
    bufferAheadSeconds = Math.min(
      MAX_BUFFER_AHEAD_SECONDS,
      Math.max(MIN_BUFFER_AHEAD_SECONDS, elapsedSec * 2 + 0.4),
    )
  }

  const playOnce = (isMseAttempt: boolean) => {
    if (stopped) return
    video.muted = true
    void video.play().then(
      () => {
        if (stopped || (isMseAttempt && !usingMse)) return
        started = true
        clearStartupTimer()
        detachStartupError()
        onReady()
        if (usingMse && mediaSource) {
          pumpListenersAttached = true
          video.addEventListener("timeupdate", onProgress)
          video.addEventListener("waiting", onProgress)
          void pump()
        }
      },
      (cause: unknown) => {
        if (stopped || (isMseAttempt && !usingMse)) return
        // Non-autoplay decode/source failures on MSE fall back once to progressive.
        if (isMseAttempt && !fellBack && !isAutoplayRejection(cause)) {
          fallbackToProgressive()
          return
        }
        stop()
        onError(cause)
      },
    )
  }

  const fallbackToProgressive = () => {
    if (stopped || fellBack || started) return
    fellBack = true
    clearStartupTimer()
    // Abort any in-flight MSE fetches/listeners before switching to progressive.
    controller.abort()
    releaseMediaSource()
    video.src = src
    playOnce(false)
  }

  function onStartupMediaError() {
    if (stopped || started || !usingMse) return
    fallbackToProgressive()
  }

  const fetchSegmentBytes = async (
    segment: Mp4Segment,
    nextSegment: Mp4Segment | undefined,
  ): Promise<{ bytes: Uint8Array<ArrayBuffer>; rangeStart: number } | null> => {
    const existing = carry
    carry = null

    if (
      existing &&
      existing.start <= segment.byteStart &&
      existing.start + existing.bytes.byteLength >= segment.byteEnd
    ) {
      carry = trimCarry(existing.bytes, existing.start, nextSegment?.byteStart)
      return { bytes: existing.bytes, rangeStart: existing.start }
    }

    if (
      existing &&
      existing.start <= segment.byteStart &&
      existing.start + existing.bytes.byteLength > segment.byteStart
    ) {
      const prefixOffset = segment.byteStart - existing.start
      const prefix = existing.bytes.subarray(prefixOffset)
      const fetchStart = segment.byteStart + prefix.byteLength
      const suffix = await fetchRange(
        src,
        fetchStart,
        segment.byteEnd - 1,
        signal,
        expectedEtag,
        false,
      )
      if (!suffix || suffix.bytes.byteLength !== segment.byteEnd - fetchStart) {
        return null
      }
      updateRunway(suffix.elapsedSec)
      const combined = new Uint8Array(segment.byteEnd - segment.byteStart)
      combined.set(prefix, 0)
      combined.set(suffix.bytes, prefix.byteLength)
      return { bytes: combined, rangeStart: segment.byteStart }
    }

    const fetched = await fetchRange(
      src,
      segment.byteStart,
      segment.byteEnd - 1,
      signal,
      expectedEtag,
      false,
    )
    if (
      !fetched ||
      fetched.bytes.byteLength !== segment.byteEnd - segment.byteStart
    ) {
      return null
    }
    updateRunway(fetched.elapsedSec)
    return { bytes: fetched.bytes, rangeStart: segment.byteStart }
  }

  const finishStreamIfComplete = () => {
    if (
      stopped ||
      !usingMse ||
      !track ||
      !mediaSource ||
      nextSegmentIndex < track.segments.length
    ) {
      return
    }
    detachPumpListeners()
    carry = null
    if (track.reachesEnd && mediaSource.readyState === "open") {
      try {
        mediaSource.endOfStream()
      } catch {
        // Ignore if MediaSource transitioned concurrently.
      }
    }
  }

  const pump = async () => {
    if (
      pumping ||
      stopped ||
      !usingMse ||
      !track ||
      !mediaSource ||
      !sourceBuffer
    ) {
      return
    }
    pumping = true
    try {
      while (!stopped && usingMse && track && mediaSource && sourceBuffer) {
        if (nextSegmentIndex >= track.segments.length) {
          finishStreamIfComplete()
          return
        }
        const ahead = bufferedAheadEnd(video) - video.currentTime
        if (ahead > bufferAheadSeconds) return
        const segment = track.segments[nextSegmentIndex]
        const nextSegment = track.segments[nextSegmentIndex + 1]
        const fetched = await fetchSegmentBytes(segment, nextSegment)
        if (stopped || !usingMse || !track || !mediaSource || !sourceBuffer) {
          return
        }
        if (!fetched) {
          detachPumpListeners()
          return
        }
        const fragment = buildMediaSegment(
          track,
          segment,
          fetched.bytes,
          fetched.rangeStart,
          sequenceNumber++,
        )
        await appendToBuffer(sourceBuffer, fragment, signal)
        nextSegmentIndex++
      }
    } catch {
      // Mid-playback fetch/append failures simply stop fetching more segments.
      detachPumpListeners()
    } finally {
      pumping = false
    }
  }

  function onProgress() {
    void pump()
  }

  const boot = async () => {
    const mse = resolveMediaSource()
    if (!mse || !canAttemptMseForHint(mse.ctor, mimeHint)) {
      fallbackToProgressive()
      return
    }

    usingMse = true

    const initial = await fetchRange(
      src,
      0,
      INITIAL_FETCH_BYTES - 1,
      signal,
      null,
      true,
    )
    if (stopped || !usingMse) return
    if (!initial) {
      fallbackToProgressive()
      return
    }
    expectedEtag = initial.etag
    updateRunway(initial.elapsedSec)

    const location = locateMoov(initial.bytes, initial.totalSize)
    if (location.status === "unsupported") {
      fallbackToProgressive()
      return
    }

    let moovBytes: Uint8Array<ArrayBuffer>
    if (location.status === "ready") {
      moovBytes = initial.bytes.subarray(location.moovStart, location.moovEnd)
    } else {
      const rest = await fetchRange(
        src,
        initial.bytes.byteLength,
        location.moovEnd - 1,
        signal,
        expectedEtag,
        false,
      )
      if (stopped || !usingMse) return
      if (
        !rest ||
        rest.bytes.byteLength !== location.moovEnd - initial.bytes.byteLength
      ) {
        fallbackToProgressive()
        return
      }
      const head = initial.bytes.subarray(location.moovStart)
      moovBytes = new Uint8Array(location.moovEnd - location.moovStart)
      moovBytes.set(head, 0)
      moovBytes.set(rest.bytes, head.byteLength)
    }

    const parsed = parseMp4VideoTrack(moovBytes, {
      maxDurationSec: maxDurationMs / 1000,
      moovEndOffset: location.moovEnd,
      totalFileSize: initial.totalSize,
    })
    if (!parsed || !mse.ctor.isTypeSupported(parsed.mimeType)) {
      fallbackToProgressive()
      return
    }

    track = parsed
    if (location.status === "ready") {
      carry = trimCarry(initial.bytes, 0, parsed.segments[0].byteStart)
    }

    const firstSegment = parsed.segments[0]
    const firstBytes = await fetchSegmentBytes(firstSegment, parsed.segments[1])
    if (stopped || !usingMse) return
    if (!firstBytes) {
      fallbackToProgressive()
      return
    }

    const initSegment = buildInitSegment(parsed)
    const firstFragment = buildMediaSegment(
      parsed,
      firstSegment,
      firstBytes.bytes,
      firstBytes.rangeStart,
      sequenceNumber++,
    )

    if (mse.managed) {
      video.disableRemotePlayback = true
    }
    // Arm the stall watchdog once the first GOP is fetched so slow networks do
    // not time out into a full progressive download, while stalled MSE open /
    // append / play still recovers cleanly.
    if (startupTimeoutMs > 0) {
      startupTimer = setTimeout(() => {
        if (stopped || started) return
        if (usingMse) fallbackToProgressive()
        else stop()
      }, startupTimeoutMs)
    }
    startupErrorAttached = true
    video.addEventListener("error", onStartupMediaError, { once: true })

    const ms = new mse.ctor()
    mediaSource = ms
    blobUrl = URL.createObjectURL(ms)
    video.src = blobUrl

    await waitForSourceOpen(ms, signal)
    if (stopped || !usingMse) return
    // The media element holds the MediaSource reference once open; revoke now.
    revokeCurrentBlobUrl()

    const sb = ms.addSourceBuffer(parsed.mimeType)
    sourceBuffer = sb
    await appendToBuffer(sb, initSegment, signal)
    if (stopped || !usingMse) return
    await appendToBuffer(sb, firstFragment, signal)
    if (stopped || !usingMse) return

    nextSegmentIndex = 1
    finishStreamIfComplete()
    playOnce(true)
  }

  void boot().catch(() => {
    if (!stopped && usingMse && !started) fallbackToProgressive()
  })

  return stop
}
