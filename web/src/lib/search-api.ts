import { query } from "@solidjs/router"

import { api } from "@/api/client"
import type { SearchResults } from "@/api/schema.gen"

import { queryPrefix } from "./query-keys"

/** The header sends a trimmed, non-empty query after the debounce. */
export const getSearchResults = query(
  (q: string) => api.search({ query: { q, limit: 8 } }),
  `${queryPrefix.search}results`,
)

/** Abortable search fetch for the live header typeahead. */
export function fetchSearchResults(
  q: string,
  signal: AbortSignal,
): Promise<SearchResults> {
  return api.search({ query: { q, limit: 8 }, signal })
}
