import { apiUrl } from "@/api/client"
import type { Clip } from "@/api/schema.gen"

const THUMBNAIL_WIDTHS = [320, 640, 1280] as const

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
