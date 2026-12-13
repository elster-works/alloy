import type { Clip, ClipPrivacy, MediaFilter } from "@/api/schema.gen"

import { MEDIA_FILTERS } from "./contracts"

export type LibrarySort = "recent" | "oldest"
export type LibraryVisibility = "any" | ClipPrivacy

export type LibrarySearch = {
  sort: LibrarySort
  media: MediaFilter
  visibility: LibraryVisibility
  group: string | null
}

export function parseLibrarySearch(search: {
  sort?: unknown
  media?: unknown
  visibility?: unknown
  group?: unknown
}): LibrarySearch {
  const { visibility, group } = search
  return {
    sort: search.sort === "oldest" ? "oldest" : "recent",
    media: MEDIA_FILTERS.find((value) => value === search.media) ?? "all",
    visibility:
      visibility === "private" ||
      visibility === "public" ||
      visibility === "unlisted"
        ? visibility
        : "any",
    group:
      typeof group === "string" &&
      (group === "none" || (group.startsWith("game:") && group.length > 5))
        ? group
        : null,
  }
}

/** Defaults stay out of the URL. Free text belongs to the shell's search box. */
export function librarySearchHref(path: string, search: LibrarySearch): string {
  const params = new URLSearchParams()
  if (search.sort !== "recent") params.set("sort", search.sort)
  if (search.media !== "all") params.set("media", search.media)
  if (search.visibility !== "any") params.set("visibility", search.visibility)
  if (search.group) params.set("group", search.group)
  const query = params.toString()
  return query ? `${path}?${query}` : path
}

type LibraryItem = Pick<
  Clip,
  "title" | "description" | "privacy" | "mediaKind" | "game" | "gameRef"
>

/** Group by name so an unlinked upload and a linked game share one chip. */
export function libraryGroupKey(
  row: Pick<LibraryItem, "game" | "gameRef">,
): string {
  const name = (row.gameRef?.name ?? row.game)?.trim()
  return name ? `game:${name.toLowerCase()}` : "none"
}

export function filterLibraryClips<T extends LibraryItem>(
  rows: T[],
  search: LibrarySearch,
  query: string,
): T[] {
  const { media, visibility, group } = search
  const text = query.trim().toLowerCase()
  return rows.filter((row) => {
    if (media !== "all" && row.mediaKind !== media) return false
    if (visibility !== "any" && row.privacy !== visibility) return false
    if (group && group !== libraryGroupKey(row)) return false
    return (
      !text ||
      [row.title, row.gameRef?.name ?? row.game ?? "", row.description ?? ""]
        .join(" ")
        .toLowerCase()
        .includes(text)
    )
  })
}
