import type { TagClipSort } from "@/api/schema.gen"

import { parseClipSort } from "./clip-sort"
import { searchString } from "./route-search"

export type TagSearch = {
  sort?: TagClipSort
  /** Game surrogate id to narrow the tag results to a single game. */
  game?: string
}

interface TagSearchInput {
  sort?: unknown
  game?: unknown
}

export function parseTagSearch(search: TagSearchInput): TagSearch {
  const sort = parseClipSort(search.sort)
  const game = searchString(search.game)
  const parsed: TagSearch = {}
  if (sort) parsed.sort = sort
  if (game) parsed.game = game
  return parsed
}

/** Resolve the effective filters, applying the page defaults. */
export function tagFilters(search: TagSearch): {
  sort: TagClipSort
  gameId?: string
} {
  const sort: TagClipSort = search.sort ?? "top"
  return search.game ? { sort, gameId: search.game } : { sort }
}
