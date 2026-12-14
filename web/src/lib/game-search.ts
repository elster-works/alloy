import type { FeedSort, MediaFilter } from "@/api/schema.gen"

import { MEDIA_FILTERS } from "./contracts"
import { DEFAULT_CLIP_SORT, parseClipSort } from "./feed-search"
import { searchEnum, searchString } from "./route-search"

export type GameSearch = {
  media: MediaFilter
  sort: FeedSort
  /** Narrow the game's feed to a single creator (user id). */
  creator: string | null
}

interface GameSearchInput {
  media?: unknown
  sort?: unknown
  creator?: unknown
}

export function parseGameSearch(search: GameSearchInput): GameSearch {
  return {
    sort: parseClipSort(search.sort) ?? DEFAULT_CLIP_SORT,
    creator: searchString(search.creator) ?? null,
    media: searchEnum(search.media, MEDIA_FILTERS) ?? "all",
  }
}
