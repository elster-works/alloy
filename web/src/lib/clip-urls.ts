import { apiUrl } from "@/api/client"
import type { Clip } from "@/api/schema.gen"

const THUMBNAIL_WIDTHS = [320, 640, 1280] as const

/**
 * `sizes` of an eagerly loaded feed-grid thumbnail. Grid columns are 300-600
 * px wide from md up and span the screen below. Every other image of a
 * clip's still (the player's poster, the viewer's backdrop) uses it with
 * the same `srcset`, so it picks the candidate the card already downloaded.
 */
export const CLIP_GRID_THUMBNAIL_SIZES = "(min-width: 768px) 480px, 100vw"

// The v1 client builds asset URLs itself, so these stay relative to the page.
export function clipSourceFileUrl(clipId: string, version?: string): string {
  return apiUrl("getClipSource", { path: { clipId }, query: { v: version } })
}

export function clipRenditionFileUrl(
  clipId: string,
  name: string,
  version?: string,
): string {
  return apiUrl("getClipRendition", {
    path: { clipId, name },
    query: { v: version },
  })
}

export function clipThumbnail(
  row: Pick<Clip, "id" | "thumbKey" | "thumbVersion">,
  width?: (typeof THUMBNAIL_WIDTHS)[number],
) {
  return row.thumbKey
    ? clipThumbnailUrl(row.id, row.thumbVersion, width)
    : undefined
}

export function clipThumbnailUrl(
  clipId: string,
  version?: string | null,
  width?: (typeof THUMBNAIL_WIDTHS)[number],
): string {
  return apiUrl("getClipThumbnail", {
    path: { clipId },
    query: { v: version ?? undefined, w: width },
  })
}

export function clipThumbnailSrcSet(
  clipId: string,
  version?: string | null,
): string {
  return THUMBNAIL_WIDTHS.map(
    (width) => `${clipThumbnailUrl(clipId, version, width)} ${width}w`,
  ).join(", ")
}
