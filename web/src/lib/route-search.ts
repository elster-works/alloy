import { type SearchParams, useLocation } from "@solidjs/router"
import { createMemo, type Accessor } from "solid-js"

/**
 * Search params, the house way: every route that reads its query string has a
 * `parse<Route>Search(input)` function in `src/lib/<route>-search.ts` that
 * keeps only valid values (defaults stay out of the URL), and its component
 * reads it through this hook:
 *
 *   const search = useRouteSearch(parseFeedSearch)
 *   <HomePage sort={search().sort ?? DEFAULT_CLIP_SORT} />
 *
 * The router's raw query values are strings (or string arrays for repeated
 * keys); the parsers take `unknown` and narrow.
 */
export function useRouteSearch<T>(
  parse: (query: SearchParams) => T,
): Accessor<T> {
  const location = useLocation()
  return createMemo(() => parse(parseSearch(location.search)))
}

/**
 * The query string as the router's `SearchParams`. Read from
 * `location.search` rather than `location.query`: the router builds a memo
 * per `query` key on first read, under its own owner, which Solid reports
 * (RUN_WITH_ANCESTOR_OWNER) for every key a page reads after setup.
 */
export function parseSearch(search: string): SearchParams {
  const query: SearchParams = {}
  for (const [key, value] of new URLSearchParams(search)) {
    const previous = query[key]
    query[key] =
      previous === undefined
        ? value
        : [...(Array.isArray(previous) ? previous : [previous]), value]
  }
  return query
}

/** Build a route URL, omitting unset filters and the empty query string. */
export function searchHref(
  path: string,
  filters: Record<string, string | null | undefined>,
): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(filters)) {
    if (value) params.set(key, value)
  }
  return params.size ? `${path}?${params}` : path
}

export function searchString(cause: unknown): string | undefined {
  if (typeof cause !== "string") return undefined
  const trimmed = cause.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

/** A flag written as `=true` (the server and the app both write it so). */
export function searchFlag(cause: unknown): boolean {
  return cause === true || cause === "true"
}

export function searchEnum<T extends string>(
  cause: unknown,
  allowed: readonly T[],
): T | undefined {
  if (typeof cause !== "string") return undefined
  return allowed.find((candidate) => candidate === cause)
}
