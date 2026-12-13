import { query } from "@solidjs/router"
import type { Accessor } from "solid-js"

import { api } from "@/api/client"
import type { Clip, ClipPage, TagClipSort, TagGames } from "@/api/schema.gen"

import { clipListEdits } from "./clip-queries"
import { createInfiniteList, type InfiniteList } from "./infinite-list"

/**
 * Hashtag pages and hashtag autocomplete.
 */

export type TagClipsFilters = {
  sort: TagClipSort
  gameId?: string
}

const tagKeys = {
  clips: "tags/clips",
  summary: "tags/summary",
  search: "tags/search",
} as const

const TAG_PAGE_LIMIT = 24

/** One page of clips carrying `tag`; `cursor` is null for the first page. */
export const getTagClipsPage = query(
  (
    tag: string,
    filters: TagClipsFilters,
    cursor: string | null,
  ): Promise<ClipPage> =>
    api.listTagClips({
      path: { tag },
      query: {
        sort: filters.sort,
        gameId: filters.gameId,
        limit: TAG_PAGE_LIMIT,
        cursor: cursor ?? undefined,
      },
    }),
  tagKeys.clips,
)

interface TagClipsListInput {
  tag: string
  filters: TagClipsFilters
}

/** A tag's clips as a "load more" list that follows clip edits. */
export function createTagClipsList(
  input: Accessor<TagClipsListInput>,
): InfiniteList<Clip> {
  return createInfiniteList({
    page: (cursor) => {
      const { tag, filters } = input()
      return getTagClipsPage(tag, filters, cursor)
    },
    id: (clip) => clip.id,
    edits: clipListEdits,
  })
}

/** The tag's clip count and the games it appears in. */
export const getTagSummary = query(
  (tag: string): Promise<TagGames> => api.listTagGames({ path: { tag } }),
  tagKeys.summary,
)

/**
 * Prefix autocomplete for the hashtag editor. Pass an already-debounced
 * query; an empty one resolves to no suggestions without a request.
 */
export const searchTags = query(async (q: string): Promise<string[]> => {
  if (!q) return []
  const result = await api.listTagSuggestions({ query: { q } })
  return result.items
}, tagKeys.search)
