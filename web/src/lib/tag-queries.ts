import { query } from "@solidjs/router"

import { api } from "@/api/client"
import type { ClipPage, TagClipSort, TagGames } from "@/api/schema.gen"

import { clipEdits } from "./clip-edits"
import { queryPrefix } from "./query-keys"

export type TagClipsFilters = {
  sort: TagClipSort
  gameId?: string
}

const TAG_PAGE_LIMIT = 24

/** One page of clips carrying `tag`; `cursor` is null for the first page. */
export const getTagClipsPage = query(
  (
    tag: string,
    filters: TagClipsFilters,
    cursor: string | null,
  ): Promise<ClipPage> =>
    clipEdits.read(() =>
      api.listTagClips({
        path: { tag },
        query: {
          sort: filters.sort,
          gameId: filters.gameId,
          limit: TAG_PAGE_LIMIT,
          cursor: cursor ?? undefined,
        },
      }),
    ),
  `${queryPrefix.tags}clips`,
)

/** The tag's clip count and the games it appears in. */
export const getTagSummary = query(
  (tag: string): Promise<TagGames> => api.listTagGames({ path: { tag } }),
  `${queryPrefix.tags}summary`,
)

/**
 * Prefix autocomplete for the hashtag editor. Pass an already-debounced
 * query; an empty one resolves to no suggestions without a request.
 */
export const searchTags = query(async (q: string): Promise<string[]> => {
  if (!q) return []
  const result = await api.listTagSuggestions({ query: { q } })
  return result.items
}, `${queryPrefix.tags}search`)
