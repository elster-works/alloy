import type {
  HardwareAcceleration,
  RenditionTierConfig,
  TranscodingCapabilities,
  TranscodingConfig,
  VideoCodec,
} from "@/api/schema.gen"
import { message, t } from "@/i18n"
import { compareRenditions } from "@/lib/contracts"

// The enum values in spec order, for the codec and backend pickers.
export const TRANSCODE_VIDEO_CODECS = [
  "h264",
  "hevc",
  "av1",
] as const satisfies readonly VideoCodec[]

export const HARDWARE_ACCELERATIONS = [
  "none",
  "nvenc",
  "qsv",
  "vaapi",
  "videotoolbox",
] as const satisfies readonly HardwareAcceleration[]

// A tier keeps config-shaped numeric fields while edited; blank inputs become
// NaN so the row can flag "required" without ever leaving a config-shaped hole.
// `codec` is null when the tier follows the global default codec.
export type LadderTier = Omit<RenditionTierConfig, "codec" | "og" | "hdr"> & {
  id: string
  codec: VideoCodec | null
  hdr: boolean
  og: boolean
}

export type TranscodingForm = Omit<TranscodingConfig, "tiers"> & {
  tiers: LadderTier[]
}

/** The inputs and row validator use the same bounds. */
export const TIER_FIELDS = [
  {
    key: "height",
    label: message("Height"),
    unit: message("px"),
    min: 144,
    max: 4320,
    error: message("Height must be an even number from 144 to 4320."),
  },
  {
    key: "maxFps",
    label: message("Max FPS"),
    unit: message("fps"),
    min: 1,
    max: 240,
    error: message("Max FPS must be from 1 to 240."),
  },
  {
    key: "maxrateKbps",
    label: message("Max bitrate"),
    unit: message("kbps"),
    min: 100,
    max: 100000,
    error: message("Max bitrate must be from 100 to 100000 kbps."),
  },
] as const

export const VIDEO_CODEC_LABELS = {
  h264: t("H.264 (AVC)"),
  hevc: t("HEVC (H.265)"),
  av1: t("AV1"),
} satisfies Record<VideoCodec, string>

export const HARDWARE_ACCELERATION_LABELS = {
  none: t("Software (CPU)"),
  nvenc: t("NVIDIA NVENC"),
  qsv: t("Intel Quick Sync"),
  vaapi: t("VA-API"),
  videotoolbox: t("Apple VideoToolbox"),
} satisfies Record<HardwareAcceleration, string>

export const AUDIO_BITRATES = [64, 96, 128, 160, 192, 256, 320] as const

const COMMON_TIER_HEIGHTS = [2160, 1440, 1080, 720, 480, 360, 240, 144]

export function firstTierError(row: RowErrors): string | undefined {
  return row.height ?? row.maxFps ?? row.maxrateKbps ?? row.codec
}

let addedTierCount = 0

/**
 * Row key for a tier added in the editor. Saved tiers are keyed by position
 * (see formFromConfig), so a counter is enough to keep these unique and works
 * on non-secure origins, where crypto.randomUUID is unavailable.
 */
export function newTierId(): string {
  addedTierCount += 1
  return `added-${addedTierCount}`
}

export function formFromConfig(
  transcoding: TranscodingConfig,
): TranscodingForm {
  return {
    ...transcoding,
    // Position keys stay stable across saves, so rows don't remount every
    // time the server hands back the config.
    tiers: sortTiers(transcoding.tiers).map((tier, index) => ({
      id: `saved-${index}`,
      ...tier,
      codec: tier.codec ?? null,
      hdr: tier.hdr ?? false,
      og: tier.og ?? false,
    })),
  }
}

/**
 * Tiers in rendition order, best first. A blank height or FPS sorts as zero,
 * so a half-filled row sinks to the bottom.
 */
export function sortTiers<T extends { height: number; maxFps: number }>(
  tiers: readonly T[],
): T[] {
  const quality = (tier: T) => ({
    height: Number.isFinite(tier.height) ? tier.height : 0,
    fps: Number.isFinite(tier.maxFps) ? tier.maxFps : 0,
  })
  return tiers.toSorted((a, b) => compareRenditions(quality(a), quality(b)))
}

/**
 * Index of the tier that powers link previews: the flagged one, or the
 * tallest tier when none is flagged. -1 only when no tier has a valid height.
 */
export function effectiveOgTierIndex(tiers: readonly LadderTier[]): number {
  const flagged = tiers.findIndex((tier) => tier.og)
  if (flagged !== -1) return flagged
  return tiers.reduce((best, tier, index) => {
    if (!Number.isFinite(tier.height)) return best
    if (best === -1 || tier.height > tiers[best].height) return index
    return best
  }, -1)
}

export function ffmpegBadgeLabel(
  capabilities: TranscodingCapabilities,
): string {
  const versionNumber = capabilities.version
    ? /^ffmpeg version (\S+)/i
        .exec(capabilities.version)?.[1]
        ?.replace(/-jellyfin$/i, "")
    : null
  const flavor = capabilities.jellyfin ? t("Jellyfin FFmpeg") : t("FFmpeg")
  return versionNumber ? `${flavor} ${versionNumber}` : flavor
}

export function formsEqual(
  form: TranscodingForm,
  saved: TranscodingConfig,
): boolean {
  if (form.videoCodec !== saved.videoCodec) return false
  if (form.hardwareAcceleration !== saved.hardwareAcceleration) return false
  if (form.vaapiDevice !== saved.vaapiDevice) return false
  if (form.quality !== saved.quality) return false
  if (form.audioBitrateKbps !== saved.audioBitrateKbps) return false
  if (form.tiers.length !== saved.tiers.length) return false
  // The form lists tiers sorted (see formFromConfig); the saved list, such
  // as one from FUNKBILD_TRANSCODE_TIERS, may not be.
  const savedTiers = sortTiers(saved.tiers)
  return form.tiers.every((tier, index) => {
    const savedTier = savedTiers[index]
    return (
      tier.height === savedTier.height &&
      tier.maxFps === savedTier.maxFps &&
      tier.maxrateKbps === savedTier.maxrateKbps &&
      tier.codec === (savedTier.codec ?? null) &&
      tier.hdr === (savedTier.hdr ?? false) &&
      tier.og === (savedTier.og ?? false)
    )
  })
}

export function findProbe(
  capabilities: TranscodingCapabilities,
  codec: VideoCodec,
  acceleration: HardwareAcceleration,
) {
  return capabilities.encoders.find(
    (probe) => probe.codec === codec && probe.acceleration === acceleration,
  )
}

/** An absent probe leaves the form usable while detection is running. */
export function encoderUnavailable(
  capabilities: TranscodingCapabilities | null,
  codec: VideoCodec,
  acceleration: HardwareAcceleration,
): boolean {
  return (
    acceleration !== "none" &&
    capabilities !== null &&
    findProbe(capabilities, codec, acceleration)?.status !== "ok"
  )
}

type RowErrors = Partial<
  Record<(typeof TIER_FIELDS)[number]["key"] | "codec", string>
>

export function validateForm(
  form: TranscodingForm,
  capabilities: TranscodingCapabilities | null,
) {
  const first = new Map<string, RowErrors>()
  let duplicateMessage: string | null = null
  const rows = form.tiers.map((tier) => {
    const errors = validateTier(tier, form, capabilities)
    if (!Number.isFinite(tier.height) || !Number.isFinite(tier.maxFps))
      return errors

    // Mark both rows without masking a more specific height error.
    const key = `${tier.height}:${tier.maxFps}:${tier.codec ?? "default"}`
    const previous = first.get(key)
    if (previous) {
      duplicateMessage = t("Tiers must differ in height, max FPS, or codec.")
      previous.height ??= duplicateMessage
      errors.height ??= duplicateMessage
    } else {
      first.set(key, errors)
    }
    return errors
  })

  const formMessage =
    rows.length < 1 || rows.length > 6
      ? t("Keep between 1 and 6 rendition tiers.")
      : duplicateMessage
  const vaapiDeviceMessage =
    form.hardwareAcceleration === "vaapi" && form.vaapiDevice.trim() === ""
      ? t("Enter a VA-API render node path.")
      : null
  const summary =
    validateAcceleration(form, capabilities) ??
    vaapiDeviceMessage ??
    formMessage
  return {
    rows,
    formMessage,
    vaapiDeviceMessage,
    valid: !summary && !rows.some(firstTierError),
    message: summary ?? firstRowMessage(rows),
  }
}

function validateTier(
  tier: LadderTier,
  form: TranscodingForm,
  capabilities: TranscodingCapabilities | null,
) {
  const errors: RowErrors = {}
  for (const { key, min, max, error } of TIER_FIELDS) {
    const value = tier[key]
    if (
      !Number.isInteger(value) ||
      value < min ||
      value > max ||
      (key === "height" && value % 2 !== 0)
    ) {
      errors[key] = t(error)
    }
  }
  if (
    tier.codec &&
    encoderUnavailable(capabilities, tier.codec, form.hardwareAcceleration)
  ) {
    errors.codec = t("{codec} isn't available with {backend} on this server.", {
      codec: VIDEO_CODEC_LABELS[tier.codec],
      backend: HARDWARE_ACCELERATION_LABELS[form.hardwareAcceleration],
    })
  }
  return errors
}

function validateAcceleration(
  { videoCodec, hardwareAcceleration }: TranscodingForm,
  capabilities: TranscodingCapabilities | null,
): string | null {
  if (!encoderUnavailable(capabilities, videoCodec, hardwareAcceleration))
    return null
  return t(
    "The selected {backend} encoder isn't available for {codec} on this server.",
    {
      backend: HARDWARE_ACCELERATION_LABELS[hardwareAcceleration],
      codec: VIDEO_CODEC_LABELS[videoCodec],
    },
  )
}

function firstRowMessage(rows: RowErrors[]): string | null {
  for (const row of rows) {
    const message = row.height ?? row.maxFps ?? row.maxrateKbps
    if (message) return message
  }
  return null
}

export function parseNumberInput(value: string): number {
  if (value.trim() === "") return Number.NaN
  return Number(value)
}

// Suggested per-height maxrate for a freshly added tier: anchored to the common
// ladder points and linearly interpolated (or extrapolated) elsewhere.
const MAXRATE_ANCHORS = [
  { height: 480, kbps: 2500 },
  { height: 720, kbps: 5000 },
  { height: 1080, kbps: 8000 },
  { height: 1440, kbps: 12000 },
  { height: 2160, kbps: 20000 },
]

export function suggestMaxrateKbps(height: number): number {
  const first = MAXRATE_ANCHORS[0]
  if (height <= first.height) {
    return clampMaxrate(Math.round((height / first.height) * first.kbps))
  }
  const upperIndex = MAXRATE_ANCHORS.findIndex(
    (anchor) => anchor.height >= height,
  )
  if (upperIndex === -1) {
    const last = MAXRATE_ANCHORS[MAXRATE_ANCHORS.length - 1]
    const prev = MAXRATE_ANCHORS[MAXRATE_ANCHORS.length - 2]
    const slope = (last.kbps - prev.kbps) / (last.height - prev.height)
    return clampMaxrate(Math.round(last.kbps + (height - last.height) * slope))
  }
  const upper = MAXRATE_ANCHORS[upperIndex]
  const lower = MAXRATE_ANCHORS[upperIndex - 1]
  const ratio = (height - lower.height) / (upper.height - lower.height)
  return clampMaxrate(
    Math.round(lower.kbps + ratio * (upper.kbps - lower.kbps)),
  )
}

function clampMaxrate(kbps: number): number {
  return Math.min(100000, Math.max(100, kbps))
}

export function nextTierHeight(tiers: readonly LadderTier[]): number {
  const used = new Set(tiers.map((tier) => tier.height))
  return COMMON_TIER_HEIGHTS.find((height) => !used.has(height)) ?? 720
}
