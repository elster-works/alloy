import type { FeedSort } from "@/api/schema.gen"
import { t } from "@/i18n"

import { searchEnum, searchString } from "./route-search"

const CLIP_SORT_KEYS = ["top", "recent"] as const

/** Feed default: newest first. Ranked feeds are opt-in. */
export const DEFAULT_CLIP_SORT: FeedSort = "recent"

export const CLIP_SORT_OPTIONS: ReadonlyArray<{
  key: FeedSort
  label: string
}> = [
  { key: "recent", label: t("Newest") },
  { key: "top", label: t("Top") },
]

export function parseClipSort(cause: unknown): FeedSort | undefined {
  return searchEnum(cause, CLIP_SORT_KEYS)
}

/** Home and hashtag feeds share URL parameters, but have different default sorts. */
export type FeedSearch = {
  sort?: FeedSort
  game?: string
}

export function parseFeedSearch(search: {
  sort?: unknown
  game?: unknown
}): FeedSearch {
  return { sort: parseClipSort(search.sort), game: searchString(search.game) }
}
