import type { Clip, ClipPrivacy, GameRef } from "@/api/schema.gen"
import { t } from "@/i18n"

import {
  clipRenditionFileUrl,
  clipSourceFileUrl,
  clipThumbnail,
  clipThumbnailSrcSet,
} from "./clip-urls"
import { formatRelativeTime } from "./date-format"
import { canPlaySource } from "./media-capability"
import { formatMediaDurationMs } from "./media-time"
import { formatCount } from "./number-format"
import { userChipData, type UserChipData } from "./user-display"

interface ClipCardData {
  clipId: string
  title: string
  game: string
  gameRef: GameRef | null
  author: UserChipData
  /** Lowercase handle (`user.username`) — always use this for profile links. */
  authorUsername: string
  views: string
  viewCount: number
  postedAt: string
  /** Full-size poster URL; omitted when the clip has no `thumbKey` yet. */
  thumbnail?: string
  /** Small (`w=320`) thumbnail for blurred letterbox washes. */
  thumbnailBlur?: string
  /** Resized copies of `thumbnail`, for a responsive `<img>`. */
  thumbnailSrcSet?: string
  thumbnailBlurHash: string | null
  fallbackSeed: string | number
  /** Stream URL of the hover preview; empty when the clip has none. */
  streamUrl: string
  /** Optional video-only MIME hint so non-MP4/unsupported previews skip MSE probing. */
  streamMime?: string
  /** Stored privacy setting — whether the card surfaces it is up to the caller. */
  privacy: ClipPrivacy
}

export function clipGameLabel(row: Pick<Clip, "gameRef" | "game">): string {
  return row.gameRef?.name ?? row.game ?? t("Uncategorised")
}

export function clipAuthor(row: Clip): UserChipData {
  return userChipData({
    id: row.authorId,
    username: row.authorUsername,
    displayName: row.authorDisplayName,
    image: row.authorImage,
  })
}

/**
 * The most a source file may average to stand in for a missing rendition in
 * a hover preview: about what the smallest built-in tier is capped at.
 */
const PREVIEW_SOURCE_MAX_BITS_PER_SECOND = 3_000_000

const VIDEO_CODEC_PREFIX = /^(?:avc[13]|hvc1|hev1|av01)\./

function previewMimeHint(
  contentType: string | null | undefined,
  codecs: string | null | undefined,
): string | undefined {
  const base = contentType?.trim().toLowerCase()
  if (!base) return undefined
  const firstCodec = codecs?.split(",")[0]?.trim()
  if (
    base === "video/mp4" &&
    firstCodec &&
    VIDEO_CODEC_PREFIX.test(firstCodec)
  ) {
    return `${base}; codecs="${firstCodec}"`
  }
  return base
}

/**
 * Hover previews are muted and small: the lowest rendition tier this browser
 * can decode is plenty. A clip without one (its source is smaller than every
 * tier, or it is still encoding) previews its source only when that is a
 * light file itself. Otherwise it gets no preview, an empty URL, rather
 * than a download of a raw upload.
 */
interface PreviewStreamInfo {
  url: string
  mime?: string
}

function previewStream(row: Clip): PreviewStreamInfo {
  if (row.mediaKind === "image") return { url: "" }
  const playable = row.renditions.filter((rendition) =>
    canPlaySource("video/mp4", rendition.codecs),
  )
  const lowest =
    playable.findLast((rendition) => !rendition.hdr) ?? playable.at(-1)
  if (lowest) {
    return {
      url: clipRenditionFileUrl(row.id, lowest.name, lowest.version),
      mime: previewMimeHint("video/mp4", lowest.codecs),
    }
  }
  // The probed source duration is missing on some clips; the playback
  // duration is close enough for an average.
  const durationMs = row.sourceDurationMs ?? row.durationMs
  if (!row.sourceVersion || !row.sourceSizeBytes || !durationMs)
    return { url: "" }
  const bitsPerSecond = (row.sourceSizeBytes * 8 * 1000) / durationMs
  if (bitsPerSecond > PREVIEW_SOURCE_MAX_BITS_PER_SECOND) return { url: "" }
  return {
    url: clipSourceFileUrl(row.id, row.sourceVersion),
    mime: previewMimeHint(
      row.playbackContentType ?? row.sourceContentType,
      row.playbackCodecs ?? row.sourceCodecs,
    ),
  }
}

export function toClipCardData(row: Clip): ClipCardData {
  const preview = previewStream(row)
  return {
    clipId: row.id,
    title: row.title,
    game: clipGameLabel(row),
    gameRef: row.gameRef,
    author: clipAuthor(row),
    authorUsername: row.authorUsername,
    views: formatCount(row.viewCount),
    viewCount: row.viewCount,
    postedAt: formatRelativeTime(row.publishedAt ?? row.createdAt),
    thumbnail: clipThumbnail(row),
    thumbnailBlur: clipThumbnail(row, 320),
    thumbnailSrcSet: row.thumbKey
      ? clipThumbnailSrcSet(row.id, row.thumbVersion)
      : undefined,
    thumbnailBlurHash: row.thumbBlurHash,
    fallbackSeed: row.gameId ?? row.id,
    streamUrl: preview.url,
    streamMime: preview.mime,
    privacy: row.privacy,
  }
}

/** A video's length for its card's thumbnail badge; stills have none. */
export function clipCardDuration(row: Clip): string | undefined {
  if (row.mediaKind !== "video" || row.durationMs === null) return undefined
  return formatMediaDurationMs(row.durationMs)
}
