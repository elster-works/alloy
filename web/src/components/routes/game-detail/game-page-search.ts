import { permalinkClipId } from "@/lib/app-paths"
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
 * first page of clips in parallel using `gameSlug` (no waterfall). At a clip
 * permalink it reads nothing: the page waits under the viewer until that
 * closes, and the navigation back to the game's address preloads it then.
 */
export function preloadGamePage(
  slug: string | undefined,
  location: { pathname: string; search: string },
): void {
  if (!slug || permalinkClipId(location.pathname) !== null) return
  const locationSearch = location.search
  const search = parseGameSearch(parseSearch(locationSearch))
  void getGame(slug)
  void getGameCreators(slug, "all")
  if (search.media !== "all") void getGameCreators(slug, search.media)
  void getFeedPage(gameFeedFilter(slug, search), search.sort, null)
}
