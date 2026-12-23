import type { Clip, ClipPrivacy, MediaFilter } from "@/api/schema.gen"

import { MEDIA_FILTERS } from "./contracts"
import { searchEnum, searchHref } from "./route-search"

export type LibrarySort = "recent" | "oldest"

export type LibrarySearch = {
  sort: LibrarySort
  media: MediaFilter
  visibility: "any" | ClipPrivacy
  group: string | null
  /** Free text matched against titles, games and descriptions. */
  q: string
}

export function parseLibrarySearch(search: {
  sort?: unknown
  media?: unknown
  visibility?: unknown
  group?: unknown
  q?: unknown
}): LibrarySearch {
  const { visibility, group } = search
  return {
    sort: search.sort === "oldest" ? "oldest" : "recent",
    media: searchEnum(search.media, MEDIA_FILTERS) ?? "all",
    visibility:
      searchEnum(visibility, ["private", "public", "unlisted"]) ?? "any",
    group:
      typeof group === "string" &&
      (group === "none" || (group.startsWith("game:") && group.length > 5))
        ? group
        : null,
    q: typeof search.q === "string" ? search.q : "",
  }
}

/** Defaults stay out of the URL. */
export function librarySearchHref(path: string, search: LibrarySearch): string {
  return searchHref(path, {
    sort: search.sort === "recent" ? undefined : search.sort,
    media: search.media === "all" ? undefined : search.media,
    visibility: search.visibility === "any" ? undefined : search.visibility,
    group: search.group,
    q: search.q || undefined,
  })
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
): T[] {
  const { media, visibility, group } = search
  const text = search.q.trim().toLowerCase()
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
