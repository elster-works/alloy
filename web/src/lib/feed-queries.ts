import { query } from "@solidjs/router"

import { api } from "@/api/client"
import type {
  ClipPage,
  FeedChipList,
  FeedSort,
  MediaFilter,
  MediaKind,
} from "@/api/schema.gen"

import { clipEdits } from "./clip-edits"
import { queryPrefix } from "./query-keys"

/** Which clips a feed lists. */
export type FeedFilter = { media?: MediaFilter } & (
  | { kind: "all" }
  | { kind: "game"; gameId?: string; gameSlug?: string; authorId?: string }
)

const DEFAULT_FEED_LIMIT = 20
const MORE_CLIPS_LIMIT = 12

/**
 * Stable string identity for a feed filter, so list keys and UI ids (toasts)
 * can never disagree about what distinguishes two filters.
 */
export function feedFilterId(filter: FeedFilter): string {
  const parts: string[] = [filter.kind]
  if (filter.kind === "game") {
    parts.push(filter.gameSlug ?? filter.gameId ?? "")
    if (filter.authorId) parts.push(filter.authorId)
  }
  parts.push(filter.media ?? "video")
  return parts.join(":")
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
  ): Promise<ClipPage> =>
    clipEdits.read(() =>
      api.listFeed({
        query: {
          filter: filter.kind,
          media: filter.media ?? "video",
          sort,
          gameId: filter.kind === "game" ? filter.gameId : undefined,
          gameSlug: filter.kind === "game" ? filter.gameSlug : undefined,
          authorId: filter.kind === "game" ? filter.authorId : undefined,
          limit: DEFAULT_FEED_LIMIT,
          cursor: cursor ?? undefined,
        },
      }),
    ),
  `${queryPrefix.feed}page`,
)

/** The game chips above the feed for a media kind. */
export const getFeedChips = query(
  (media: MediaFilter = "video"): Promise<FeedChipList> =>
    api.listFeedChips({ query: { media } }),
  `${queryPrefix.feed}chips`,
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
    const query = {
      media,
      sort: "recent",
      excludeClipId: clipId,
      limit: MORE_CLIPS_LIMIT,
    } as const
    if (gameId) {
      const sameGame = await api.listFeed({
        query: { ...query, filter: "game", gameId },
      })
      if (sameGame.items.length) return sameGame
    }
    return api.listFeed({ query: { ...query, filter: "all" } })
  },
  `${queryPrefix.feed}more`,
)
