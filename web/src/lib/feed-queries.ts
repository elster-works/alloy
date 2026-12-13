import { query } from "@solidjs/router"
import type { Accessor } from "solid-js"

import { api } from "@/api/client"
import type {
  Clip,
  ClipPage,
  FeedChipList,
  FeedSort,
  MediaFilter,
  MediaKind,
} from "@/api/schema.gen"

import { clipListEdits } from "./clip-queries"
import { createInfiniteList, type InfiniteList } from "./infinite-list"

/**
 * The home and game feeds, the feed's game chips, and "more clips" beside a clip.
 */

/** Which clips a feed lists. */
export type FeedFilter = { media?: MediaFilter } & (
  | { kind: "all" }
  | { kind: "game"; gameId: string; authorId?: string }
)

const feedKeys = {
  page: "feed/page",
  chips: "feed/chips",
  more: "feed/more",
} as const

const DEFAULT_FEED_LIMIT = 20
const MORE_CLIPS_LIMIT = 12

function filterKey(filter: FeedFilter): readonly string[] {
  const media = filter.media ?? "video"
  if (filter.kind !== "game") return [filter.kind, media]
  if (filter.authorId) return ["game", filter.gameId, filter.authorId, media]
  return ["game", filter.gameId, media]
}

/**
 * Stable string identity for a feed filter, so list keys and UI ids (toasts)
 * can never disagree about what distinguishes two filters.
 */
export function feedFilterId(filter: FeedFilter): string {
  return filterKey(filter).join(":")
}

/**
 * One page of a feed: `cursor` is null for the first page. Pass the same
 * arguments from a route `preload` and the page so they share the request.
 */
export const getFeedPage = query(
  (
    filter: FeedFilter,
    sort: FeedSort,
    cursor: string | null,
    limit: number = DEFAULT_FEED_LIMIT,
  ): Promise<ClipPage> =>
    api.listFeed({
      query: {
        filter: filter.kind,
        media: filter.media ?? "video",
        sort,
        gameId: filter.kind === "game" ? filter.gameId : undefined,
        authorId: filter.kind === "game" ? filter.authorId : undefined,
        limit,
        cursor: cursor ?? undefined,
      },
    }),
  feedKeys.page,
)

interface FeedListInput {
  filter: FeedFilter
  sort: FeedSort
  limit?: number
}

/**
 * A feed as a "load more" list of clips that follows clip edits
 * (`clipListEdits`). A changed filter or sort starts over from page one.
 *
 *   const list = createFeedList(() => ({ filter: props.filter, sort: props.sort }))
 */
export function createFeedList(
  input: Accessor<FeedListInput>,
): InfiniteList<Clip> {
  return createInfiniteList({
    page: (cursor) => {
      const { filter, sort, limit } = input()
      return getFeedPage(filter, sort, cursor, limit ?? DEFAULT_FEED_LIMIT)
    },
    id: (clip) => clip.id,
    edits: clipListEdits,
  })
}

/** The game chips above the feed for a media kind. */
export const getFeedChips = query(
  (media: MediaFilter = "video"): Promise<FeedChipList> =>
    api.listFeedChips({ query: { media } }),
  feedKeys.chips,
)

/**
 * Recent clips to show beside a clip, excluding it. Prefers the same game when
 * set, falling back to all recent clips if uncategorised or empty. `viewerId`
 * separates cache entries per viewer (browse-gated instances return 401 when
 * signed out).
 */
export const getMoreClips = query(
  async (
    clipId: string,
    gameId: string | null,
    media: MediaKind,
    viewerId: string | null,
  ): Promise<ClipPage> => {
    void viewerId
    if (gameId) {
      const sameGame = await api.listFeed({
        query: {
          filter: "game",
          gameId,
          media,
          sort: "recent",
          excludeClipId: clipId,
          limit: MORE_CLIPS_LIMIT,
        },
      })
      if (sameGame.items.length > 0) return sameGame
    }
    return api.listFeed({
      query: {
        filter: "all",
        media,
        sort: "recent",
        excludeClipId: clipId,
        limit: MORE_CLIPS_LIMIT,
      },
    })
  },
  feedKeys.more,
)
