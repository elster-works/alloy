import type { FeedSort } from "@/api/schema.gen"

import { DEFAULT_CLIP_SORT, parseClipSort } from "./clip-sort"
import { searchString } from "./route-search"

export type HomeSearch = {
  sort?: FeedSort
  game?: string
}

interface HomeSearchInput {
  sort?: unknown
  game?: unknown
}

export function parseHomeSearch(search: HomeSearchInput): HomeSearch {
  const sort = parseClipSort(search.sort)
  const game = searchString(search.game)
  const parsed: HomeSearch = {}
  if (sort) parsed.sort = sort
  if (game) parsed.game = game
  return parsed
}

/** The `listFeed` filter a home search selects. */
type HomeFeedFilter = { kind: "all" } | { kind: "game"; gameId: string }

export function homeFeedFilter(search: HomeSearch): HomeFeedFilter {
  if (search.game) return { kind: "game", gameId: search.game }
  return { kind: "all" }
}

export function homeFeedSort(search: HomeSearch): FeedSort {
  return search.sort ?? DEFAULT_CLIP_SORT
}
