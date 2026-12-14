import type { MediaFilter } from "@/api/schema.gen"

import { MEDIA_FILTERS } from "./contracts"
import { searchEnum, searchString } from "./route-search"

const SORT_KEYS = ["recent", "oldest", "views"] as const

export type ProfileClipSort = (typeof SORT_KEYS)[number]

type ProfileClipSearch = {
  media?: MediaFilter
  sort?: ProfileClipSort
  game?: string
}

interface ProfileClipSearchInput {
  media?: unknown
  sort?: unknown
  game?: unknown
}

export function parseProfileClipSearch(
  search: ProfileClipSearchInput,
): ProfileClipSearch {
  return {
    media: searchEnum(search.media, MEDIA_FILTERS),
    sort: searchEnum(search.sort, SORT_KEYS),
    game: searchString(search.game),
  }
}
