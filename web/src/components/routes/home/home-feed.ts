import type { FeedSort, MediaFilter } from "@/api/schema.gen"
import { getFeedChips, getFeedPage, type FeedFilter } from "@/lib/feed-queries"
import {
  DEFAULT_CLIP_SORT,
  parseFeedSearch,
  type FeedSearch,
} from "@/lib/feed-search"
import { parseSearch } from "@/lib/route-search"

interface HomeFeed {
  filter: FeedFilter
  sort: FeedSort
}

/** What the home feed (or `/screenshots`) lists for a search. */
export function homeFeed(search: FeedSearch, media: MediaFilter): HomeFeed {
  return {
    filter: search.game
      ? { kind: "game", gameId: search.game, media }
      : { kind: "all", media },
    sort: search.sort ?? DEFAULT_CLIP_SORT,
  }
}

/**
 * Route preload for `/` and `/screenshots`: starts the chips and the first
 * page with the same arguments the page reads, so the `query` cache hands
 * both over.
 */
export function preloadHomeFeed(locationSearch: string, media: MediaFilter) {
  const { filter, sort } = homeFeed(
    parseFeedSearch(parseSearch(locationSearch)),
    media,
  )
  void getFeedChips(media)
  void getFeedPage(filter, sort, null)
}
