import type { FeedSort, MediaFilter } from "@/api/schema.gen"
import { FEED_PAGE_LIMIT } from "@/components/routes/home/home-feed"
import { gameHref } from "@/lib/app-paths"
import { DEFAULT_CLIP_SORT } from "@/lib/clip-sort"
import { getFeedPage, type FeedFilter } from "@/lib/feed-queries"
import { getGame, getGameCreators } from "@/lib/game-queries"
import {
  gameClipsSort,
  parseGameSearch,
  type GameSearch,
} from "@/lib/game-search"
import { parseSearch } from "@/lib/route-search"

/** Search params for the game page; the defaults stay out of the URL. */
export function gamePageSearch(
  sort: FeedSort,
  creator: string | null,
  media: MediaFilter,
): GameSearch {
  return {
    sort: sort === DEFAULT_CLIP_SORT ? undefined : sort,
    creator: creator ?? undefined,
    media: media === "all" ? undefined : media,
  }
}

/** `/games/<slug>` with `search` in its query string. */
export function gamePageHref(slug: string, search: GameSearch): string {
  const params = new URLSearchParams()
  if (search.sort) params.set("sort", search.sort)
  if (search.creator) params.set("creator", search.creator)
  if (search.media) params.set("media", search.media)
  const query = params.toString()
  return query ? `${gameHref(slug)}?${query}` : gameHref(slug)
}

/** The feed a game page lists: every kind of media unless narrowed. */
export function gameFeedFilter(
  gameId: string,
  creator: string | null,
  media: MediaFilter,
): FeedFilter {
  return { kind: "game", media, gameId, authorId: creator ?? undefined }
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
  const media = search.media ?? "all"
  void getGameCreators(slug, "all")
  if (media !== "all") void getGameCreators(slug, media)
  getGame(slug).then(
    (game) =>
      void getFeedPage(
        gameFeedFilter(game.id, search.creator ?? null, media),
        gameClipsSort(search),
        null,
        FEED_PAGE_LIMIT,
      ).catch(() => {
        // The page reads it again and shows the failure.
      }),
    () => {
      // The page reads the game again and shows the failure.
    },
  )
}
