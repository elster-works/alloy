import { sanitizeTag } from "@/lib/contracts"
import { parseFeedSearch, type FeedSearch } from "@/lib/feed-search"
import { parseSearch } from "@/lib/route-search"
import {
  getTagClipsPage,
  getTagSummary,
  type TagClipsFilters,
} from "@/lib/tag-queries"

export function tagFilters(search: FeedSearch): TagClipsFilters {
  const sort = search.sort ?? "top"
  return search.game ? { sort, gameId: search.game } : { sort }
}

/**
 * Route preload for `/tags/:tag`: the summary and the first page of clips,
 * with the arguments the page reads.
 */
export function preloadTagPage(
  rawTag: string | undefined,
  locationSearch: string,
): void {
  if (!rawTag) return
  const tag = sanitizeTag(rawTag)
  const filters = tagFilters(parseFeedSearch(parseSearch(locationSearch)))
  getTagSummary(tag).catch(() => {
    // The page reads it again and shows the failure.
  })
  getTagClipsPage(tag, filters, null).catch(() => {
    // The page reads it again and shows the failure.
  })
}
