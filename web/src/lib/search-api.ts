import { query } from "@solidjs/router"

import { api } from "@/api/client"

import { queryPrefix } from "./query-keys"

/** The header sends a trimmed, non-empty query after the debounce. */
export const getSearchResults = query(
  (q: string) => api.search({ query: { q, limit: 8 } }),
  `${queryPrefix.search}results`,
)
