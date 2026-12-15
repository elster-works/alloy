import { getFeedPage, type FeedFilter } from "@/lib/feed-queries"
import { getGame, getGameCreators } from "@/lib/game-queries"
import { parseGameSearch, type GameSearch } from "@/lib/game-search"
import { parseSearch } from "@/lib/route-search"

export function gameFeedFilter(
  gameSlug: string,
  search: GameSearch,
): FeedFilter {
  return {
    kind: "game",
    media: search.media,
    gameSlug,
    authorId: search.creator ?? undefined,
  }
}

/**
 * Route preload for `/games/:gameId`: starts the game, its creators, and the
 * first page of clips in parallel using `gameSlug` (no waterfall).
 */
export function preloadGamePage(
  slug: string | undefined,
  locationSearch: string,
): void {
  if (!slug) return
  const search = parseGameSearch(parseSearch(locationSearch))
  void getGame(slug)
  void getGameCreators(slug, "all")
  if (search.media !== "all") void getGameCreators(slug, search.media)
  void getFeedPage(gameFeedFilter(slug, search), search.sort, null)
}
