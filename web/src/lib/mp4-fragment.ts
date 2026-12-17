// Pure progressive-MP4 to fragmented-MP4 (fMP4) repackager for MSE hover
// previews. Reads only the video track's sample tables from a faststart `moov`
// box, groups keyframes into fetchable byte-range segments, and wraps fetched
// video samples in ISO BMFF `ftyp`/`moov` + `moof`/`mdat` boxes without audio.

/** Largest `moov` box we will pull into memory before falling back. */
export const MAX_MOOV_BYTES = 2 * 1024 * 1024
/** Largest single byte-range span we will fetch for one segment. */
export const MAX_SEGMENT_BYTES = 8 * 1024 * 1024
/** Upper bound on sample table entries to guard against crafted inputs. */
const MAX_SAMPLE_COUNT = 1_000_000
/** Smallest target duration per segment when coalescing frequent keyframes. */
const DEFAULT_MIN_SEGMENT_SEC = 1.5

const INT32_MIN = -0x8000_0000
const INT32_MAX = 0x7fff_ffff
const LEADING_SKIPPABLE_BOXES = new Set(["free", "skip", "wide", "pdin"])

interface BoxSlice {
  type: string
  start: number
  bodyStart: number
  end: number
}

export type MoovLocation =
  | { status: "ready"; moovStart: number; moovEnd: number }
  | { status: "need_more"; moovStart: number; moovEnd: number }
  | { status: "unsupported" }

export interface Mp4Segment {
  /** 0-based inclusive index into the track's materialized sample arrays. */
  startSample: number
  /** 0-based exclusive index into the track's materialized sample arrays. */
  endSample: number
  /** Inclusive byte offset in the source MP4 file. */
  byteStart: number
  /** Exclusive byte offset in the source MP4 file. */
  byteEnd: number
  /** Cumulative decode timestamp of `startSample` in `timescale` units. */
  baseDecodeTime: number
  /** Approximate start time in seconds. */
  startTimeSec: number
  /** Sum of sample durations in this segment, in seconds. */
  durationSec: number
}

export interface ParsedMp4VideoTrack {
  /** Video-only RFC 6381 codec string (e.g. `avc1.64001F`). */
  codec: string
  /** Full MSE MIME type (`video/mp4; codecs="..."`). */
  mimeType: string
  timescale: number
  durationSec: number
  editMediaTime: number
  hasCto: boolean
  /** 36-byte display/rotation matrix from the source `tkhd`. */
  tkhdMatrix: Uint8Array<ArrayBuffer>
  /** 16.16 fixed-point display width from `tkhd`. */
  widthFixed: number
  /** 16.16 fixed-point display height from `tkhd`. */
  heightFixed: number
  /** Verbatim `stsd` box bytes (preserves avcC/hvcC/av1C, colr, pasp, HDR). */
  stsdRaw: Uint8Array<ArrayBuffer>
  /** Number of samples materialized in the typed arrays below. */
  sampleCount: number
  /** Total video samples in the source file. */
  totalSampleCount: number
  /** True when the last segment covers through the final sample of the file. */
  reachesEnd: boolean
  sizes: Uint32Array<ArrayBuffer>
  durations: Uint32Array<ArrayBuffer>
  cto: Int32Array<ArrayBuffer>
  offsets: Float64Array<ArrayBuffer>
  /** 1 for sync samples (keyframes), 0 otherwise. */
  syncFlags: Uint8Array<ArrayBuffer>
  segments: readonly Mp4Segment[]
}

export interface ParseMp4Options {
  /** Stop materializing segments once cumulative duration reaches this limit. */
  maxDurationSec?: number
  /** Coalesce consecutive short GOPs up to at least this duration. */
  minSegmentSec?: number
  /** Byte offset where `moov` ended in the source file, for offset validation. */
  moovEndOffset?: number
  /** Total source file size in bytes when known, for offset validation. */
  totalFileSize?: number
}

function readFourCC(bytes: Uint8Array, offset: number): string {
  return String.fromCharCode(
    bytes[offset],
    bytes[offset + 1],
    bytes[offset + 2],
    bytes[offset + 3],
  )
}

function readUint64Safe(view: DataView, offset: number): number | null {
  const high = view.getUint32(offset, false)
  const low = view.getUint32(offset + 4, false)
  // Above 2^53 - 1 loses integer precision in IEEE 754 doubles.
  if (high > 0x001f_ffff) return null
  return high * 0x1_0000_0000 + low
}

function readInt64Safe(view: DataView, offset: number): number | null {
  const high = view.getInt32(offset, false)
  const low = view.getUint32(offset + 4, false)
  if (high > 0x001f_ffff || high < -0x0020_0000) return null
  return high * 0x1_0000_0000 + low
}

function hex2(value: number): string {
  return value.toString(16).toUpperCase().padStart(2, "0")
}

function reverseBits32(value: number): number {
  let out = 0
  for (let i = 0; i < 32; i++) {
    out = out * 2 + ((value >>> i) & 1)
  }
  return out
}

/**
 * Scans the start of a progressive MP4 to locate its `moov` box. Files whose
 * `moov` trails `mdat`, files already fragmented (`moof`), or `moov` boxes
 * larger than `MAX_MOOV_BYTES` return `"unsupported"`.
 */
export function locateMoov(
  bytes: Uint8Array,
  totalFileSize?: number,
): MoovLocation {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  let pos = 0
  let first = true
  while (pos + 8 <= bytes.byteLength) {
    const rawSize = view.getUint32(pos, false)
    const type = readFourCC(bytes, pos + 4)
    let headerSize = 8
    let boxSize: number
    if (rawSize === 1) {
      if (pos + 16 > bytes.byteLength) return { status: "unsupported" }
      const large = readUint64Safe(view, pos + 8)
      if (large === null || large < 16) return { status: "unsupported" }
      headerSize = 16
      boxSize = large
    } else if (rawSize === 0) {
      if (totalFileSize === undefined || totalFileSize <= pos + 8)
        return { status: "unsupported" }
      boxSize = totalFileSize - pos
    } else {
      if (rawSize < 8) return { status: "unsupported" }
      boxSize = rawSize
    }
    const boxEnd = pos + boxSize
    if (
      !Number.isSafeInteger(boxEnd) ||
      boxSize < headerSize ||
      (totalFileSize !== undefined && boxEnd > totalFileSize)
    ) {
      return { status: "unsupported" }
    }
    if (first) {
      if (type !== "ftyp") return { status: "unsupported" }
      first = false
      pos = boxEnd
      continue
    }
    if (type === "moov") {
      if (boxEnd > MAX_MOOV_BYTES) return { status: "unsupported" }
      if (boxEnd <= bytes.byteLength) {
        return { status: "ready", moovStart: pos, moovEnd: boxEnd }
      }
      return { status: "need_more", moovStart: pos, moovEnd: boxEnd }
    }
    if (LEADING_SKIPPABLE_BOXES.has(type)) {
      pos = boxEnd
      continue
    }
    // `mdat`, `moof`, or anything unexpected before `moov`.
    return { status: "unsupported" }
  }
  return { status: "unsupported" }
}

function iterChildBoxes(
  bytes: Uint8Array,
  view: DataView,
  start: number,
  end: number,
): BoxSlice[] {
  const out: BoxSlice[] = []
  let pos = start
  while (pos + 8 <= end) {
    const rawSize = view.getUint32(pos, false)
    const type = readFourCC(bytes, pos + 4)
    let headerSize = 8
    let boxSize: number
    if (rawSize === 1) {
      if (pos + 16 > end) break
      const large = readUint64Safe(view, pos + 8)
      if (large === null || large < 16) break
      headerSize = 16
      boxSize = large
    } else if (rawSize === 0) {
      boxSize = end - pos
    } else {
      if (rawSize < 8) break
      boxSize = rawSize
    }
    const boxEnd = pos + boxSize
    if (boxSize < headerSize || boxEnd > end) break
    out.push({ type, start: pos, bodyStart: pos + headerSize, end: boxEnd })
    pos = boxEnd
  }
  return out
}

function findChildBox(
  bytes: Uint8Array,
  view: DataView,
  start: number,
  end: number,
  type: string,
): BoxSlice | null {
  for (const child of iterChildBoxes(bytes, view, start, end)) {
    if (child.type === type) return child
  }
  return null
}

/**
 * Derives the exact RFC 6381 video codec string from `stsd`'s single visual
 * sample entry (`avcC`, `hvcC`, or `av1C`). Returns null for unknown codecs or
 * multi-entry sample descriptions.
 */
function parseCodecFromStsd(
  bytes: Uint8Array,
  view: DataView,
  stsd: BoxSlice,
): string | null {
  if (stsd.end - stsd.bodyStart < 8) return null
  const entryCount = view.getUint32(stsd.bodyStart + 4, false)
  if (entryCount !== 1) return null
  const entries = iterChildBoxes(bytes, view, stsd.bodyStart + 8, stsd.end)
  const entry = entries[0]
  if (!entry) return null
  // VisualSampleEntry fixed fields are 78 bytes before child config boxes.
  const childStart = entry.bodyStart + 78
  if (childStart > entry.end) return null
  const children = iterChildBoxes(bytes, view, childStart, entry.end)

  if (entry.type === "avc1" || entry.type === "avc3") {
    const avcC = children.find((child) => child.type === "avcC")
    if (!avcC || avcC.end - avcC.bodyStart < 4) return null
    const p = avcC.bodyStart
    if (bytes[p] !== 1) return null
    return `${entry.type}.${hex2(bytes[p + 1])}${hex2(bytes[p + 2])}${hex2(bytes[p + 3])}`
  }

  if (entry.type === "hvc1" || entry.type === "hev1") {
    const hvcC = children.find((child) => child.type === "hvcC")
    if (!hvcC || hvcC.end - hvcC.bodyStart < 13) return null
    const p = hvcC.bodyStart
    if (bytes[p] !== 1) return null
    const profileByte = bytes[p + 1]
    const space = ["", "A", "B", "C"][(profileByte >> 6) & 0x03]
    const tier = (profileByte & 0x20) !== 0 ? "H" : "L"
    const profileIdc = profileByte & 0x1f
    const compat = reverseBits32(view.getUint32(p + 2, false))
      .toString(16)
      .toUpperCase()
    const levelIdc = bytes[p + 12]
    const constraints: number[] = []
    for (let i = 0; i < 6; i++) {
      constraints.push(bytes[p + 6 + i])
    }
    while (
      constraints.length > 1 &&
      constraints[constraints.length - 1] === 0
    ) {
      constraints.pop()
    }
    const constraintText = constraints
      .map((byte) => byte.toString(16).toUpperCase())
      .join(".")
    return `${entry.type}.${space}${profileIdc}.${compat}.${tier}${levelIdc}.${constraintText}`
  }

  if (entry.type === "av01") {
    const av1C = children.find((child) => child.type === "av1C")
    if (!av1C || av1C.end - av1C.bodyStart < 4) return null
    const p = av1C.bodyStart
    // AV1CodecConfigurationRecord: marker (1) << 7 | version (1).
    if (bytes[p] !== 0x81) return null
    const b1 = bytes[p + 1]
    const b2 = bytes[p + 2]
    const profile = (b1 >> 5) & 0x07
    const level = (b1 & 0x1f).toString().padStart(2, "0")
    const tier = (b2 & 0x80) !== 0 ? "H" : "M"
    const highBitDepth = (b2 & 0x40) !== 0
    const twelveBit = (b2 & 0x20) !== 0
    const bitDepth = highBitDepth ? (twelveBit ? "12" : "10") : "08"
    return `av01.${profile}.${level}${tier}.${bitDepth}`
  }

  return null
}

/**
 * Parses a single-entry `elst` box. Returns `{ present: false, mediaTime: 0 }`
 * when absent, `{ present: true, mediaTime }` for a normal forward single edit,
 * or `null` for complex/multi-entry/non-1x edit lists so the caller falls back.
 */
function parseEditList(
  bytes: Uint8Array,
  view: DataView,
  trak: BoxSlice,
): { present: boolean; mediaTime: number } | null {
  const edts = findChildBox(bytes, view, trak.bodyStart, trak.end, "edts")
  if (!edts) return { present: false, mediaTime: 0 }
  const elst = findChildBox(bytes, view, edts.bodyStart, edts.end, "elst")
  if (!elst) return { present: false, mediaTime: 0 }
  if (elst.end - elst.bodyStart < 8) return null
  const version = bytes[elst.bodyStart]
  const entryCount = view.getUint32(elst.bodyStart + 4, false)
  if (entryCount === 0) return { present: false, mediaTime: 0 }
  if (entryCount !== 1) return null
  if (version === 0) {
    if (elst.end - elst.bodyStart < 20) return null
    const mediaTime = view.getInt32(elst.bodyStart + 12, false)
    const mediaRateInt = view.getInt16(elst.bodyStart + 16, false)
    const mediaRateFrac = view.getInt16(elst.bodyStart + 18, false)
    if (mediaTime < 0 || mediaRateInt !== 1 || mediaRateFrac !== 0) return null
    return { present: true, mediaTime }
  }
  if (version === 1) {
    if (elst.end - elst.bodyStart < 28) return null
    const mediaTime = readInt64Safe(view, elst.bodyStart + 16)
    const mediaRateInt = view.getInt16(elst.bodyStart + 24, false)
    const mediaRateFrac = view.getInt16(elst.bodyStart + 26, false)
    if (
      mediaTime === null ||
      mediaTime < 0 ||
      mediaRateInt !== 1 ||
      mediaRateFrac !== 0
    ) {
      return null
    }
    return { present: true, mediaTime }
  }
  return null
}

/**
 * Parses the first video track from a complete `moov` box and materializes the
 * sample metadata and GOP-aligned segments needed up to `options.maxDurationSec`.
 * Returns null if the track cannot be safely fragmented.
 */
export function parseMp4VideoTrack(
  moovBox: Uint8Array,
  options: ParseMp4Options = {},
): ParsedMp4VideoTrack | null {
  if (moovBox.byteLength < 8) return null
  const view = new DataView(
    moovBox.buffer,
    moovBox.byteOffset,
    moovBox.byteLength,
  )
  const topBoxes = iterChildBoxes(moovBox, view, 0, moovBox.byteLength)
  const moov = topBoxes.find((box) => box.type === "moov")
  if (!moov) return null

  const moovChildren = iterChildBoxes(moovBox, view, moov.bodyStart, moov.end)
  // Already-fragmented MP4s carry `mvex` and empty sample tables.
  if (moovChildren.some((child) => child.type === "mvex")) return null

  for (const trak of moovChildren) {
    if (trak.type !== "trak") continue
    const mdia = findChildBox(moovBox, view, trak.bodyStart, trak.end, "mdia")
    if (!mdia) continue
    const hdlr = findChildBox(moovBox, view, mdia.bodyStart, mdia.end, "hdlr")
    if (!hdlr || hdlr.end - hdlr.bodyStart < 12) continue
    if (readFourCC(moovBox, hdlr.bodyStart + 8) !== "vide") continue

    return parseVideoTrak(moovBox, view, trak, mdia, options)
  }
  return null
}

function parseVideoTrak(
  bytes: Uint8Array,
  view: DataView,
  trak: BoxSlice,
  mdia: BoxSlice,
  options: ParseMp4Options,
): ParsedMp4VideoTrack | null {
  const tkhd = findChildBox(bytes, view, trak.bodyStart, trak.end, "tkhd")
  const mdhd = findChildBox(bytes, view, mdia.bodyStart, mdia.end, "mdhd")
  const minf = findChildBox(bytes, view, mdia.bodyStart, mdia.end, "minf")
  const stbl =
    minf && findChildBox(bytes, view, minf.bodyStart, minf.end, "stbl")
  if (!tkhd || !mdhd || !stbl) return null

  // Parse tkhd matrix + display width/height (supports version 0 and 1).
  if (tkhd.end - tkhd.bodyStart < 1) return null
  const tkhdVersion = bytes[tkhd.bodyStart]
  const matrixOffset = tkhd.bodyStart + (tkhdVersion === 0 ? 40 : 52)
  if (tkhdVersion > 1 || matrixOffset + 44 > tkhd.end) return null
  const tkhdMatrix = new Uint8Array(36)
  tkhdMatrix.set(bytes.subarray(matrixOffset, matrixOffset + 36))
  const widthFixed = view.getUint32(matrixOffset + 36, false)
  const heightFixed = view.getUint32(matrixOffset + 40, false)

  // Parse mdhd timescale and duration.
  if (mdhd.end - mdhd.bodyStart < 1) return null
  const mdhdVersion = bytes[mdhd.bodyStart]
  let timescale: number
  let trackDuration: number | null
  if (mdhdVersion === 0) {
    if (mdhd.end - mdhd.bodyStart < 20) return null
    timescale = view.getUint32(mdhd.bodyStart + 12, false)
    trackDuration = view.getUint32(mdhd.bodyStart + 16, false)
  } else if (mdhdVersion === 1) {
    if (mdhd.end - mdhd.bodyStart < 32) return null
    timescale = view.getUint32(mdhd.bodyStart + 20, false)
    trackDuration = readUint64Safe(view, mdhd.bodyStart + 24)
  } else {
    return null
  }
  if (timescale === 0 || trackDuration === null) return null

  const editList = parseEditList(bytes, view, trak)
  if (!editList) return null

  const stsd = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stsd")
  const stts = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stts")
  const stsc = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stsc")
  const stsz = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stsz")
  const stco = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stco")
  const co64 = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "co64")
  const stss = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "stss")
  const ctts = findChildBox(bytes, view, stbl.bodyStart, stbl.end, "ctts")
  const chunkBox = stco ?? co64
  if (!stsd || !stts || !stsc || !stsz || !chunkBox) return null

  const codec = parseCodecFromStsd(bytes, view, stsd)
  if (!codec) return null

  // Validate stsz header and sample count.
  if (stsz.end - stsz.bodyStart < 12) return null
  const fixedSampleSize = view.getUint32(stsz.bodyStart + 4, false)
  const totalSampleCount = view.getUint32(stsz.bodyStart + 8, false)
  if (totalSampleCount === 0 || totalSampleCount > MAX_SAMPLE_COUNT) return null
  if (
    fixedSampleSize === 0 &&
    stsz.bodyStart + 12 + totalSampleCount * 4 > stsz.end
  ) {
    return null
  }

  // Parse stss (sync sample 0-based indices) when present.
  let keyframes: number[] | null = null
  if (stss) {
    if (stss.end - stss.bodyStart < 8) return null
    const keyCount = view.getUint32(stss.bodyStart + 4, false)
    if (keyCount === 0 || stss.bodyStart + 8 + keyCount * 4 > stss.end) {
      return null
    }
    keyframes = []
    let prev = -1
    for (let i = 0; i < keyCount; i++) {
      const sampleIndex = view.getUint32(stss.bodyStart + 8 + i * 4, false) - 1
      if (
        sampleIndex < 0 ||
        sampleIndex >= totalSampleCount ||
        sampleIndex <= prev
      ) {
        return null
      }
      keyframes.push(sampleIndex)
      prev = sampleIndex
    }
    if (keyframes[0] !== 0) return null
  }

  // Scan stts to compute decode durations and determine how many samples are
  // needed for `maxDurationSec` without allocating arrays for an entire long clip.
  if (stts.end - stts.bodyStart < 8) return null
  const sttsEntryCount = view.getUint32(stts.bodyStart + 4, false)
  if (stts.bodyStart + 8 + sttsEntryCount * 8 > stts.end) return null

  const maxTicks =
    options.maxDurationSec !== undefined && options.maxDurationSec > 0
      ? options.maxDurationSec * timescale
      : Number.POSITIVE_INFINITY
  const minSegmentTicks =
    (options.minSegmentSec ?? DEFAULT_MIN_SEGMENT_SEC) * timescale

  // Build candidate segment boundaries [startSample, endSample) on keyframes.
  const segmentBounds: {
    start: number
    end: number
    baseDts: number
    ticks: number
  }[] = []
  let sampleIdx = 0
  let cumulativeDts = 0
  let totalTicks = 0
  let keyIdx = 0
  let segStart = 0
  let segBaseDts = 0
  let segTicks = 0

  const isKeyAt = (idx: number): boolean => {
    if (keyframes === null) return true
    while (keyIdx < keyframes.length && keyframes[keyIdx] < idx) keyIdx++
    return keyIdx < keyframes.length && keyframes[keyIdx] === idx
  }

  for (let e = 0; e < sttsEntryCount; e++) {
    const runCount = view.getUint32(stts.bodyStart + 8 + e * 8, false)
    const delta = view.getUint32(stts.bodyStart + 12 + e * 8, false)
    if (delta === 0) return null
    for (let j = 0; j < runCount; j++) {
      if (sampleIdx >= totalSampleCount) return null
      if (
        sampleIdx > segStart &&
        segTicks >= minSegmentTicks &&
        isKeyAt(sampleIdx)
      ) {
        segmentBounds.push({
          start: segStart,
          end: sampleIdx,
          baseDts: segBaseDts,
          ticks: segTicks,
        })
        segStart = sampleIdx
        segBaseDts = cumulativeDts
        segTicks = 0
      }
      cumulativeDts += delta
      segTicks += delta
      totalTicks += delta
      sampleIdx++
    }
  }
  if (sampleIdx !== totalSampleCount) return null
  if (segStart < totalSampleCount) {
    segmentBounds.push({
      start: segStart,
      end: totalSampleCount,
      baseDts: segBaseDts,
      ticks: segTicks,
    })
  }

  // Keep only the segments whose start time falls inside `maxTicks` (always
  // keeping at least segment 0).
  const keptBounds: typeof segmentBounds = []
  for (const bound of segmentBounds) {
    if (keptBounds.length > 0 && bound.baseDts >= maxTicks) break
    keptBounds.push(bound)
  }
  if (keptBounds.length === 0) return null
  const materializedCount = keptBounds[keptBounds.length - 1].end
  const reachesEnd = materializedCount === totalSampleCount

  // Materialize sample durations for `[0 .. materializedCount)`.
  const durations = new Uint32Array(materializedCount)
  let di = 0
  for (let e = 0; e < sttsEntryCount && di < materializedCount; e++) {
    const runCount = view.getUint32(stts.bodyStart + 8 + e * 8, false)
    const delta = view.getUint32(stts.bodyStart + 12 + e * 8, false)
    const take = Math.min(runCount, materializedCount - di)
    durations.fill(delta, di, di + take)
    di += take
  }

  // Materialize sample sizes.
  const sizes = new Uint32Array(materializedCount)
  if (fixedSampleSize > 0) {
    sizes.fill(fixedSampleSize)
  } else {
    for (let i = 0; i < materializedCount; i++) {
      sizes[i] = view.getUint32(stsz.bodyStart + 12 + i * 4, false)
    }
  }

  // Materialize composition time offsets (`ctts`) when present.
  const hasCtts = ctts !== null
  const rawCto = new Float64Array(materializedCount)
  if (ctts) {
    if (ctts.end - ctts.bodyStart < 8) return null
    const cttsVersion = bytes[ctts.bodyStart]
    if (cttsVersion > 1) return null
    const cttsCount = view.getUint32(ctts.bodyStart + 4, false)
    if (ctts.bodyStart + 8 + cttsCount * 8 > ctts.end) return null
    let ci = 0
    for (let e = 0; e < cttsCount && ci < materializedCount; e++) {
      const runCount = view.getUint32(ctts.bodyStart + 8 + e * 8, false)
      const offsetVal =
        cttsVersion === 1
          ? view.getInt32(ctts.bodyStart + 12 + e * 8, false)
          : view.getUint32(ctts.bodyStart + 12 + e * 8, false)
      const take = Math.min(runCount, materializedCount - ci)
      rawCto.fill(offsetVal, ci, ci + take)
      ci += take
    }
    if (ci < materializedCount) return null
  }

  // Compute the opening GOP's earliest presentation time.
  let openingMinPts = Number.POSITIVE_INFINITY
  {
    let dts = 0
    const firstEnd = keptBounds[0].end
    for (let i = 0; i < firstEnd; i++) {
      const pts = dts + rawCto[i]
      if (pts < openingMinPts) openingMinPts = pts
      dts += durations[i]
    }
  }
  if (!Number.isFinite(openingMinPts)) return null

  // If an edit list trims into the middle of GOP 0 (`mediaTime > openingMinPts`,
  // e.g. a stream-copy `-ss` trim), shifting by `mediaTime` would place the
  // opening keyframe below MSE's `appendWindowStart` (0) and cause browsers to
  // drop GOP 0, while ignoring `elst` would reveal trimmed-away frames. Fall
  // back to native progressive playback for those files.
  if (editList.present && editList.mediaTime > openingMinPts) return null

  // Normalize the opening GOP's earliest PTS to 0 (handles both B-frame `elst`
  // offsets and files with positive `ctts` and no/zero `elst`). Because
  // `openingMinPts` includes sample 0 (`dts = 0`), sample 0 stays at PTS >= 0.
  const editMediaTime = openingMinPts

  const hasCto = hasCtts || editMediaTime !== 0
  const cto = new Int32Array(materializedCount)
  if (hasCto) {
    for (let i = 0; i < materializedCount; i++) {
      const shifted = rawCto[i] - editMediaTime
      if (shifted < INT32_MIN || shifted > INT32_MAX) return null
      cto[i] = shifted
    }
  }

  // Materialize sample file byte offsets from `stsc` + `stco`/`co64`.
  if (chunkBox.end - chunkBox.bodyStart < 8 || stsc.end - stsc.bodyStart < 8) {
    return null
  }
  const is64 = stco === null
  const chunkCount = view.getUint32(chunkBox.bodyStart + 4, false)
  const chunkEntryBytes = is64 ? 8 : 4
  if (
    chunkCount === 0 ||
    chunkBox.bodyStart + 8 + chunkCount * chunkEntryBytes > chunkBox.end
  ) {
    return null
  }
  const stscCount = view.getUint32(stsc.bodyStart + 4, false)
  if (stscCount === 0 || stsc.bodyStart + 8 + stscCount * 12 > stsc.end) {
    return null
  }

  const offsets = new Float64Array(materializedCount)
  let osi = 0
  let prevFirstChunk = -1
  for (let r = 0; r < stscCount && osi < materializedCount; r++) {
    const entryBase = stsc.bodyStart + 8 + r * 12
    const firstChunk = view.getUint32(entryBase, false) - 1
    const samplesPerChunk = view.getUint32(entryBase + 4, false)
    const sampleDescIndex = view.getUint32(entryBase + 8, false)
    if (
      sampleDescIndex !== 1 ||
      samplesPerChunk === 0 ||
      firstChunk < 0 ||
      (r === 0 && firstChunk !== 0) ||
      firstChunk <= prevFirstChunk
    ) {
      return null
    }
    prevFirstChunk = firstChunk
    const nextChunk =
      r + 1 < stscCount ? view.getUint32(entryBase + 12, false) - 1 : chunkCount
    if (nextChunk <= firstChunk || nextChunk > chunkCount) return null
    for (let c = firstChunk; c < nextChunk && osi < materializedCount; c++) {
      const chunkOffset = is64
        ? readUint64Safe(view, chunkBox.bodyStart + 8 + c * 8)
        : view.getUint32(chunkBox.bodyStart + 8 + c * 4, false)
      if (chunkOffset === null) return null
      let pos = chunkOffset
      for (let s = 0; s < samplesPerChunk && osi < materializedCount; s++) {
        offsets[osi] = pos
        pos += sizes[osi]
        if (!Number.isSafeInteger(pos)) return null
        osi++
      }
    }
  }
  if (osi !== materializedCount) return null

  // Mark sync samples in a compact byte array.
  const syncFlags = new Uint8Array(materializedCount)
  if (keyframes === null) {
    syncFlags.fill(1)
  } else {
    for (const k of keyframes) {
      if (k >= materializedCount) break
      syncFlags[k] = 1
    }
  }

  // Compute and validate each segment's byte range and packed video size.
  const minOffset = options.moovEndOffset ?? 0
  const maxOffset = options.totalFileSize
  const segments: Mp4Segment[] = []
  for (const bound of keptBounds) {
    let byteStart = Number.POSITIVE_INFINITY
    let byteEnd = 0
    let totalVideoBytes = 0
    for (let i = bound.start; i < bound.end; i++) {
      const start = offsets[i]
      const size = sizes[i]
      const end = start + size
      if (start < byteStart) byteStart = start
      if (end > byteEnd) byteEnd = end
      totalVideoBytes += size
    }
    const span = byteEnd - byteStart
    if (
      !Number.isFinite(byteStart) ||
      byteStart < minOffset ||
      span <= 0 ||
      span > MAX_SEGMENT_BYTES ||
      // Overlapping sample offsets could otherwise inflate mdat past the fetched span.
      totalVideoBytes <= 0 ||
      totalVideoBytes > span ||
      (maxOffset !== undefined && byteEnd > maxOffset)
    ) {
      return null
    }
    segments.push({
      startSample: bound.start,
      endSample: bound.end,
      byteStart,
      byteEnd,
      baseDecodeTime: bound.baseDts,
      startTimeSec: bound.baseDts / timescale,
      durationSec: bound.ticks / timescale,
    })
  }

  const stsdRaw = new Uint8Array(stsd.end - stsd.start)
  stsdRaw.set(bytes.subarray(stsd.start, stsd.end))

  return {
    codec,
    mimeType: `video/mp4; codecs="${codec}"`,
    timescale,
    durationSec: (trackDuration > 0 ? trackDuration : totalTicks) / timescale,
    editMediaTime,
    hasCto,
    tkhdMatrix,
    widthFixed,
    heightFixed,
    stsdRaw,
    sampleCount: materializedCount,
    totalSampleCount,
    reachesEnd,
    sizes,
    durations,
    cto,
    offsets,
    syncFlags,
    segments,
  }
}

function writeAscii(target: Uint8Array, offset: number, text: string): void {
  for (let i = 0; i < text.length; i++) {
    target[offset + i] = text.charCodeAt(i)
  }
}

function makeBox(
  type: string,
  ...parts: Uint8Array[]
): Uint8Array<ArrayBuffer> {
  let length = 8
  for (const part of parts) length += part.byteLength
  const out = new Uint8Array(length)
  const view = new DataView(out.buffer)
  view.setUint32(0, length, false)
  writeAscii(out, 4, type)
  let pos = 8
  for (const part of parts) {
    out.set(part, pos)
    pos += part.byteLength
  }
  return out
}

function concatBytes(...parts: Uint8Array[]): Uint8Array<ArrayBuffer> {
  let length = 0
  for (const part of parts) length += part.byteLength
  const out = new Uint8Array(length)
  let pos = 0
  for (const part of parts) {
    out.set(part, pos)
    pos += part.byteLength
  }
  return out
}

/**
 * Builds the ISO BMFF initialization segment (`ftyp` + `moov` with `mvex`) for
 * the video-only fragmented stream.
 */
export function buildInitSegment(
  track: ParsedMp4VideoTrack,
): Uint8Array<ArrayBuffer> {
  const ftypBody = new Uint8Array(24)
  writeAscii(ftypBody, 0, "isom")
  new DataView(ftypBody.buffer).setUint32(4, 512, false)
  writeAscii(ftypBody, 8, "isomiso5iso6mp41")
  const ftyp = makeBox("ftyp", ftypBody)

  const mvhd = new Uint8Array(100)
  const mvhdView = new DataView(mvhd.buffer)
  mvhdView.setUint32(12, track.timescale, false)
  mvhdView.setUint32(16, 0, false)
  mvhdView.setUint32(20, 0x0001_0000, false) // rate 1.0
  mvhdView.setUint16(24, 0x0100, false) // volume 1.0
  mvhdView.setUint32(36, 0x0001_0000, false) // identity matrix
  mvhdView.setUint32(52, 0x0001_0000, false)
  mvhdView.setUint32(68, 0x4000_0000, false)
  mvhdView.setUint32(96, 2, false) // next_track_id

  const tkhd = new Uint8Array(84)
  const tkhdView = new DataView(tkhd.buffer)
  tkhdView.setUint32(0, 0x0000_0003, false) // version 0, enabled | in_movie
  tkhdView.setUint32(12, 1, false) // track_id = 1
  tkhd.set(track.tkhdMatrix, 40)
  tkhdView.setUint32(76, track.widthFixed, false)
  tkhdView.setUint32(80, track.heightFixed, false)

  const mdhd = new Uint8Array(24)
  const mdhdView = new DataView(mdhd.buffer)
  mdhdView.setUint32(12, track.timescale, false)
  mdhdView.setUint16(20, 0x55c4, false) // language "und"

  const hdlr = new Uint8Array(37)
  writeAscii(hdlr, 8, "vide")
  writeAscii(hdlr, 24, "VideoHandler\0")

  const vmhd = new Uint8Array(12)
  vmhd[3] = 1 // flags = 1

  const urlBox = makeBox("url ", new Uint8Array([0, 0, 0, 1]))
  const dref = makeBox("dref", new Uint8Array([0, 0, 0, 0, 0, 0, 0, 1]), urlBox)
  const dinf = makeBox("dinf", dref)

  const empty8 = new Uint8Array(8)
  const empty12 = new Uint8Array(12)
  const stbl = makeBox(
    "stbl",
    track.stsdRaw,
    makeBox("stts", empty8),
    makeBox("stsc", empty8),
    makeBox("stsz", empty12),
    makeBox("stco", empty8),
  )

  const minf = makeBox("minf", makeBox("vmhd", vmhd), dinf, stbl)
  const mdia = makeBox(
    "mdia",
    makeBox("mdhd", mdhd),
    makeBox("hdlr", hdlr),
    minf,
  )
  const trak = makeBox("trak", makeBox("tkhd", tkhd), mdia)

  const trex = new Uint8Array(24)
  const trexView = new DataView(trex.buffer)
  trexView.setUint32(4, 1, false) // track_id = 1
  trexView.setUint32(8, 1, false) // default_sample_description_index = 1
  const mvex = makeBox("mvex", makeBox("trex", trex))

  const moov = makeBox("moov", makeBox("mvhd", mvhd), trak, mvex)
  return concatBytes(ftyp, moov)
}

/**
 * Wraps one segment's video samples (extracted from `rangeBytes`, which starts
 * at file offset `rangeStart`) into an ISO BMFF `moof` + `mdat` media fragment.
 */
export function buildMediaSegment(
  track: ParsedMp4VideoTrack,
  segment: Mp4Segment,
  rangeBytes: Uint8Array,
  rangeStart: number,
  sequenceNumber: number,
): Uint8Array<ArrayBuffer> {
  if (
    rangeStart > segment.byteStart ||
    rangeStart + rangeBytes.byteLength < segment.byteEnd
  ) {
    throw new RangeError("rangeBytes does not cover the requested segment")
  }
  const sampleCount = segment.endSample - segment.startSample
  const { hasCto } = track

  const mfhd = new Uint8Array(8)
  new DataView(mfhd.buffer).setUint32(4, sequenceNumber, false)

  const tfhd = new Uint8Array(8)
  const tfhdView = new DataView(tfhd.buffer)
  tfhdView.setUint32(0, 0x0002_0000, false) // default-base-is-moof
  tfhdView.setUint32(4, 1, false) // track_id = 1

  const tfdt = new Uint8Array(12)
  const tfdtView = new DataView(tfdt.buffer)
  tfdtView.setUint32(0, 0x0100_0000, false) // version 1 (64-bit)
  tfdtView.setBigUint64(4, BigInt(segment.baseDecodeTime), false)

  const fieldsPerSample = hasCto ? 4 : 3
  const trun = new Uint8Array(12 + sampleCount * fieldsPerSample * 4)
  const trunView = new DataView(trun.buffer)
  const trunFlags =
    0x0000_01 | 0x0001_00 | 0x0002_00 | 0x0004_00 | (hasCto ? 0x0008_00 : 0)
  trunView.setUint32(0, ((hasCto ? 1 : 0) << 24) | trunFlags, false)
  trunView.setUint32(4, sampleCount, false)

  let totalVideoBytes = 0
  let p = 12
  for (let i = segment.startSample; i < segment.endSample; i++) {
    const duration = track.durations[i]
    const size = track.sizes[i]
    const flags = track.syncFlags[i] === 1 ? 0x0200_0000 : 0x0101_0000
    trunView.setUint32(p, duration, false)
    p += 4
    trunView.setUint32(p, size, false)
    p += 4
    trunView.setUint32(p, flags, false)
    p += 4
    if (hasCto) {
      trunView.setInt32(p, track.cto[i], false)
      p += 4
    }
    totalVideoBytes += size
  }

  const moofSize =
    8 +
    (8 + mfhd.byteLength) +
    (8 + (8 + tfhd.byteLength) + (8 + tfdt.byteLength) + (8 + trun.byteLength))
  // data_offset points past `moof` and the 8-byte `mdat` header.
  trunView.setInt32(8, moofSize + 8, false)

  const traf = makeBox(
    "traf",
    makeBox("tfhd", tfhd),
    makeBox("tfdt", tfdt),
    makeBox("trun", trun),
  )
  const moof = makeBox("moof", makeBox("mfhd", mfhd), traf)

  const mdat = new Uint8Array(8 + totalVideoBytes)
  new DataView(mdat.buffer).setUint32(0, 8 + totalVideoBytes, false)
  writeAscii(mdat, 4, "mdat")
  let dst = 8
  for (let i = segment.startSample; i < segment.endSample; i++) {
    const rel = track.offsets[i] - rangeStart
    const size = track.sizes[i]
    mdat.set(rangeBytes.subarray(rel, rel + size), dst)
    dst += size
  }

  return concatBytes(moof, mdat)
}
