import type { Clip, ClipPrivacy, GameRef } from "@/api/schema.gen"
import { t } from "@/i18n"

import {
  clipSourceFileUrl,
  clipRenditionFileUrl,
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
  /** Stream URL used for the hover-to-play preview. */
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
 * Hover previews are muted, small, and often several at once — the lowest
 * rendition tier this browser can decode is plenty and a large bandwidth win
 * over the full stream, which stays the fallback for clips without a playable
 * rendition.
 */
function previewStreamUrl(row: Clip): string {
  if (row.mediaKind === "image") return ""
  const playable = row.renditions.filter((rendition) =>
    canPlaySource("video/mp4", rendition.codecs),
  )
  const lowest =
    playable.findLast((rendition) => !rendition.hdr) ?? playable.at(-1)
  if (!lowest) {
    return clipSourceFileUrl(row.id, row.sourceVersion ?? undefined)
  }
  return clipRenditionFileUrl(row.id, lowest.name, lowest.version)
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
