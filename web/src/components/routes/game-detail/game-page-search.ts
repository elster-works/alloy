import { getFeedPage, type FeedFilter } from "@/lib/feed-queries"
import { getGame, getGameCreators } from "@/lib/game-queries"
import { parseGameSearch, type GameSearch } from "@/lib/game-search"
import { parseSearch } from "@/lib/route-search"

export function gameFeedFilter(gameId: string, search: GameSearch): FeedFilter {
  return {
    kind: "game",
    media: search.media,
    gameId,
    authorId: search.creator ?? undefined,
  }
}

/**
 * Route preload for `/games/:gameId`: the game, its creators and, once the
 * game's id is known, the first page of its clips, with the arguments the
 * page reads.
 */
export function preloadGamePage(
  slug: string | undefined,
  locationSearch: string,
): void {
  if (!slug) return
  const search = parseGameSearch(parseSearch(locationSearch))
  void getGameCreators(slug, "all")
  if (search.media !== "all") void getGameCreators(slug, search.media)
  getGame(slug)
    .then((game) =>
      getFeedPage(gameFeedFilter(game.id, search), search.sort, null),
    )
    .catch(() => {
      // The page reads the game and feed again and shows any failure.
    })
}
