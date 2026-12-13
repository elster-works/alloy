import type { FeedSort } from "@/api/schema.gen"
import { t } from "@/i18n"

import { searchEnum } from "./route-search"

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
