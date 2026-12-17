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

/**
 * Hover previews are muted and small: the lowest rendition tier this browser
 * can decode is plenty. A clip without one (its source is smaller than every
 * tier, or it is still encoding) previews its source only when that is a
 * light file itself. Otherwise it gets no preview, an empty URL, rather
 * than a download of a raw upload.
 */
function previewStreamUrl(row: Clip): string {
  if (row.mediaKind === "image") return ""
  const playable = row.renditions.filter((rendition) =>
    canPlaySource("video/mp4", rendition.codecs),
  )
  const lowest =
    playable.findLast((rendition) => !rendition.hdr) ?? playable.at(-1)
  if (lowest) return clipRenditionFileUrl(row.id, lowest.name, lowest.version)
  // The probed source duration is missing on some clips; the playback
  // duration is close enough for an average.
  const durationMs = row.sourceDurationMs ?? row.durationMs
  if (!row.sourceVersion || !row.sourceSizeBytes || !durationMs) return ""
  const bitsPerSecond = (row.sourceSizeBytes * 8 * 1000) / durationMs
  return bitsPerSecond <= PREVIEW_SOURCE_MAX_BITS_PER_SECOND
    ? clipSourceFileUrl(row.id, row.sourceVersion)
    : ""
}

export function toClipCardData(row: Clip): ClipCardData {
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
    streamUrl: previewStreamUrl(row),
    privacy: row.privacy,
  }
}

/** A video's length for its card's thumbnail badge; stills have none. */
export function clipCardDuration(row: Clip): string | undefined {
  if (row.mediaKind !== "video" || row.durationMs === null) return undefined
  return formatMediaDurationMs(row.durationMs)
}
