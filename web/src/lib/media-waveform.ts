import { createEffect, createMemo, createSignal, type Accessor } from "solid-js"

import type { Clip } from "@/api/schema.gen"
import { t } from "@/i18n"

import { createMediaCache } from "./media-cache"

/** Number of min/max samples kept for one source. */
const PEAK_COUNT = 1_200
/**
 * Finished peaks kept after their last editor leaves. Decoding a waveform
 * reads the whole audio track, while the peaks themselves are a few KB.
 */
const MAX_WAVEFORM_CACHE_ENTRIES = 16
/** Limit whole-file decoding for server audio and the Web Audio fallback. */
const MAX_DECODE_BYTES = 512 * 1024 * 1024
/**
 * Peaks only need the envelope, so audio decodes at a low rate to keep the
 * decoded buffer small. Not every browser allows the lowest rates.
 */
const DECODE_SAMPLE_RATES = [8_000, 22_050, 44_100]
const SAMPLE_POINTS_PER_PEAK = 16
const NORMALIZATION_PERCENTILE = 0.98

export type MediaWaveformStatus =
  | "loading"
  | "ready"
  | "no-audio"
  | "empty"
  | "error"

export type ClipAudioMetadata = Pick<
  Clip,
  "mediaKind" | "waveformVersion" | "sourceVideoCodec" | "sourceAudioCodec"
>

/**
 * Whether probed server metadata confirms a video clip has no audio stream.
 * `sourceVideoCodec` is only populated after the source is probed, so requiring
 * it avoids treating unprobed clips or missing waveform assets as silent.
 */
export function clipHasNoAudioTrack(clip: ClipAudioMetadata): boolean {
  return (
    clip.mediaKind === "video" &&
    clip.waveformVersion === null &&
    Boolean(clip.sourceVideoCodec) &&
    !clip.sourceAudioCodec
  )
}

/** Label shown over the waveform lane when no peaks are rendered. */
export function waveformStatusLabel(
  status: MediaWaveformStatus,
): string | null {
  switch (status) {
    case "ready":
      return null
    case "loading":
      return t("Loading…")
    case "no-audio":
      return t("No audio track")
    case "empty":
    case "error":
      return t("Unavailable")
  }
}

interface MediaWaveformData {
  peaks: Float32Array
  durationMs: number
  hasAudio: boolean
}

export interface MediaWaveformState extends MediaWaveformData {
  status: MediaWaveformStatus
}

const EMPTY_WAVEFORM_DATA: MediaWaveformData = {
  peaks: new Float32Array(),
  durationMs: 0,
  hasAudio: false,
}

/**
 * A URL for media the server holds, the file itself for a local one. The
 * page's content security policy does not let scripts fetch `blob:` URLs,
 * so a picked file cannot be read through its object URL.
 */
type WaveformSource = string | Blob

type WaveformRequest = {
  source: WaveformSource
  key: string
  durationMs: number
}
type WaveformOutcome = { key: string; data: MediaWaveformData | null }

/**
 * Loads a waveform for an editor source. A cache key should include the
 * source version when a URL can be reused for changed bytes.
 * Decoding stops when the last editor using it leaves.
 */
export function useMediaWaveform(
  media: Accessor<WaveformSource | null>,
  cacheKey: Accessor<string | null>,
  durationHintMs: Accessor<number> = () => 0,
  noAudio: Accessor<boolean> = () => false,
): Accessor<MediaWaveformState> {
  const request = createMemo<WaveformRequest | null>(
    () => {
      const source = media()
      const key = cacheKey()
      const durationMs = finiteDurationMs(durationHintMs())
      return source && key
        ? { source, key: `${key}:${durationMs}`, durationMs }
        : null
    },
    { equals: (a, b) => a?.key === b?.key && a?.source === b?.source },
  )
  const [outcome, setOutcome] = createSignal<WaveformOutcome | null>(null)

  createEffect(request, (next) => {
    if (!next || finishedWaveforms.get(next.key)) return
    return subscribeWaveform(next, setOutcome)
  })

  return createMemo(() => {
    const hintMs = durationHintMs()
    const current = request()
    if (!current) {
      return {
        ...EMPTY_WAVEFORM_DATA,
        durationMs: hintMs,
        status: noAudio() ? "no-audio" : "empty",
      }
    }
    const settled = outcome()
    const result = settled?.key === current.key ? settled.data : undefined
    const data = finishedWaveforms.get(current.key) ?? result
    if (!data) {
      return {
        ...EMPTY_WAVEFORM_DATA,
        durationMs: current.durationMs || Math.max(0, hintMs),
        status: data === null ? "error" : "loading",
      }
    }
    return {
      ...data,
      durationMs: data.durationMs > 0 || hintMs <= 0 ? data.durationMs : hintMs,
      status: data.hasAudio ? "ready" : "no-audio",
    }
  })
}

const finishedWaveforms = createMediaCache<MediaWaveformData>(
  MAX_WAVEFORM_CACHE_ENTRIES,
)
type WaveformListener = (outcome: WaveformOutcome) => void
const pendingWaveforms = new Map<
  string,
  {
    controller: AbortController
    listeners: Set<WaveformListener>
  }
>()

/** Editors showing the same source share one decode until the last one leaves. */
function subscribeWaveform(
  request: WaveformRequest,
  onOutcome: WaveformListener,
): () => void {
  const { key, source, durationMs } = request
  let entry = pendingWaveforms.get(key)
  if (!entry) {
    const controller = new AbortController()
    const listeners = new Set<WaveformListener>()
    entry = { controller, listeners }
    pendingWaveforms.set(key, entry)
    void loadMediaWaveform(source, durationMs, controller.signal)
      .catch(() => null)
      .then((data) => {
        if (controller.signal.aborted) return
        pendingWaveforms.delete(key)
        if (data) finishedWaveforms.set(key, data)
        for (const listener of listeners) listener({ key, data })
      })
  }
  const { controller, listeners } = entry
  listeners.add(onOutcome)
  return () => {
    listeners.delete(onOutcome)
    if (listeners.size > 0 || pendingWaveforms.get(key) !== entry) return
    pendingWaveforms.delete(key)
    controller.abort()
  }
}

async function loadMediaWaveform(
  source: WaveformSource,
  durationHintMs: number,
  signal: AbortSignal,
): Promise<MediaWaveformData> {
  if (
    typeof source !== "string" &&
    durationHintMs > 0 &&
    typeof AudioDecoder !== "undefined"
  ) {
    try {
      return await streamLocalWaveform(source, durationHintMs, signal)
    } catch (error) {
      signal.throwIfAborted()
      // Web Audio can support codecs that WebCodecs does not expose.
      if (source.size > MAX_DECODE_BYTES) throw error
    }
  }
  const bytes = await readSource(source, signal)
  signal.throwIfAborted()

  const hintedSeconds = durationHintMs / 1000
  // The decoder can't tell "no audio" from "can't decode", so a container
  // without a sound track answers before decoding.
  if (mp4HasAudioTrack(bytes) === false) {
    return { ...EMPTY_WAVEFORM_DATA, durationMs: hintedSeconds * 1000 }
  }

  const buffer = await decodeAudio(bytes)
  signal.throwIfAborted()
  const durationSeconds = Math.max(
    hintedSeconds,
    Number.isFinite(buffer.duration) ? buffer.duration : 0,
  )
  if (!(durationSeconds > 0)) {
    return { ...EMPTY_WAVEFORM_DATA, durationMs: 0, hasAudio: true }
  }

  const envelope = createEnvelope(durationSeconds)
  envelope.add(buffer, 0)
  return envelope.finish()
}

/** Demux only the audio track, keeping decoded PCM for one chunk at a time. */
async function streamLocalWaveform(
  source: Blob,
  durationMs: number,
  signal: AbortSignal,
): Promise<MediaWaveformData> {
  const { Input, BlobSource, MP4, QTFF, MATROSKA, WEBM, AudioBufferSink } =
    await import("mediabunny")
  signal.throwIfAborted()
  const input = new Input({
    source: new BlobSource(source),
    formats: [MP4, QTFF, WEBM, MATROSKA],
  })
  const dispose = () => input.dispose()
  signal.addEventListener("abort", dispose, { once: true })
  try {
    const track = await input.getPrimaryAudioTrack()
    if (!track) return { ...EMPTY_WAVEFORM_DATA, durationMs }
    const envelope = createEnvelope(durationMs / 1000)
    const sink = new AudioBufferSink(track)
    let decoded = false
    for await (const { buffer, timestamp } of sink.buffers()) {
      signal.throwIfAborted()
      envelope.add(buffer, timestamp)
      decoded = true
    }
    if (!decoded) throw new Error("No audio samples decoded")
    return envelope.finish()
  } finally {
    signal.removeEventListener("abort", dispose)
    dispose()
  }
}

function createEnvelope(durationSeconds: number) {
  const minima = new Float32Array(PEAK_COUNT).fill(1)
  const maxima = new Float32Array(PEAK_COUNT).fill(-1)
  function add(buffer: AudioBuffer, timestamp: number) {
    const sampleRate = buffer.sampleRate
    const bucketFrames = Math.max(
      1,
      (durationSeconds * sampleRate) / PEAK_COUNT,
    )
    const stride = Math.max(
      1,
      Math.floor(bucketFrames / SAMPLE_POINTS_PER_PEAK),
    )
    const channelData = Array.from(
      { length: buffer.numberOfChannels },
      (_, channel) => buffer.getChannelData(channel),
    )
    for (let frame = 0; frame < buffer.length; frame += stride) {
      const bucket = Math.floor(
        ((timestamp + frame / sampleRate) / durationSeconds) * PEAK_COUNT,
      )
      if (bucket < 0 || bucket >= PEAK_COUNT) continue

      let minimum = 1
      let maximum = -1
      for (const channel of channelData) {
        const value = channel[frame] ?? 0
        minimum = Math.min(minimum, value)
        maximum = Math.max(maximum, value)
      }
      minima[bucket] = Math.min(minima[bucket] ?? 1, minimum)
      maxima[bucket] = Math.max(maxima[bucket] ?? -1, maximum)
    }
  }
  function finish(): MediaWaveformData {
    const peaks = new Float32Array(PEAK_COUNT * 2)
    const amplitudes: number[] = []
    for (let index = 0; index < PEAK_COUNT; index++) {
      const minimum = minima[index] === 1 ? 0 : (minima[index] ?? 0)
      const maximum = maxima[index] === -1 ? 0 : (maxima[index] ?? 0)
      peaks[index * 2] = minimum
      peaks[index * 2 + 1] = maximum
      const amplitude = Math.max(Math.abs(minimum), Math.abs(maximum))
      if (amplitude > 0) amplitudes.push(amplitude)
    }
    amplitudes.sort((left, right) => left - right)
    const reference =
      amplitudes[
        Math.floor((amplitudes.length - 1) * NORMALIZATION_PERCENTILE)
      ] ?? 0
    const gain = reference > 0 ? 0.92 / reference : 1
    for (let index = 0; index < peaks.length; index++) {
      peaks[index] = clampAmplitude((peaks[index] ?? 0) * gain)
    }

    return {
      peaks,
      durationMs: durationSeconds * 1000,
      hasAudio: true,
    }
  }
  return { add, finish }
}

async function readSource(
  source: WaveformSource,
  signal: AbortSignal,
): Promise<ArrayBuffer> {
  if (typeof source !== "string") {
    if (source.size > MAX_DECODE_BYTES) {
      throw new Error("Waveform source is too large to decode")
    }
    return source.arrayBuffer()
  }
  const response = await fetch(source, {
    credentials: mediaRequestCredentials(source),
    signal,
  })
  if (!response.ok) {
    throw new Error(`Waveform source answered ${response.status}`)
  }
  const length = Number(response.headers.get("content-length"))
  if (length > MAX_DECODE_BYTES) {
    void response.body?.cancel()
    throw new Error("Waveform source is too large to decode")
  }
  const bytes = await response.arrayBuffer()
  if (bytes.byteLength > MAX_DECODE_BYTES) {
    throw new Error("Waveform source is too large to decode")
  }
  return bytes
}

async function decodeAudio(bytes: ArrayBuffer): Promise<AudioBuffer> {
  for (const sampleRate of DECODE_SAMPLE_RATES) {
    let context: OfflineAudioContext
    try {
      context = new OfflineAudioContext(1, 1, sampleRate)
    } catch {
      continue
    }
    return context.decodeAudioData(bytes)
  }
  throw new Error("Audio decoding is unavailable")
}

// Read four-byte MP4 box types directly, without allocating a string for every byte of moov.
const FTYP = 0x66747970
const MOOV = 0x6d6f6f76
const HDLR = 0x68646c72
const SOUN = 0x736f756e

/**
 * Whether an MP4 file declares a sound track: walks the top-level boxes to
 * `moov` and looks for a `soun` handler inside it. Null when the bytes are
 * not an MP4 file, so the decoder decides.
 */
function mp4HasAudioTrack(bytes: ArrayBuffer): boolean | null {
  const view = new DataView(bytes)
  if (view.byteLength < 12 || view.getUint32(4) !== FTYP) return null
  let offset = 0
  while (offset + 8 <= view.byteLength) {
    let size = view.getUint32(offset)
    const type = view.getUint32(offset + 4)
    let header = 8
    if (size === 1 && offset + 16 <= view.byteLength) {
      size = Number(view.getBigUint64(offset + 8))
      header = 16
    } else if (size === 0) {
      size = view.byteLength - offset
    }
    if (size < header) return null
    if (type === MOOV) {
      const end = Math.min(view.byteLength, offset + size)
      // `hdlr` box: type, 4 bytes version/flags, 4 bytes pre_defined, then
      // the handler type.
      for (let at = offset + header; at + 16 <= end; at++) {
        if (view.getUint32(at) === HDLR && view.getUint32(at + 12) === SOUN) {
          return true
        }
      }
      return false
    }
    offset += size
  }
  return null
}

/** Server clips need the session cookie; blob previews take no credentials. */
function mediaRequestCredentials(mediaUrl: string): RequestCredentials {
  const { protocol } = new URL(mediaUrl, window.location.href)
  return protocol === "http:" || protocol === "https:" ? "include" : "omit"
}

function finiteDurationMs(durationMs: number): number {
  return Number.isFinite(durationMs) ? Math.max(0, Math.round(durationMs)) : 0
}

function clampAmplitude(value: number): number {
  return Number.isFinite(value) ? Math.min(1, Math.max(-1, value)) : 0
}
