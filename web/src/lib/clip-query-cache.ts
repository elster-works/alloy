import { query, revalidate } from "@solidjs/router"

/**
 * Direct access to the router's `query` cache, for the few places that write
 * a known value instead of refetching. Each
 * helper takes the `query` function and its arguments, so the value type is
 * the query's own:
 *
 *   setQueryValue(getClip, [clipId], row)
 *   cachedQueryValue(getClip, clipId) // Clip | undefined
 *
 * Lists change in place through `clipListEdits` (clip-edits.ts), which
 * every mounted `createInfiniteList` of clips listens to; a detail read is
 * replaced with `setQueryValue`.
 */

/** A router `query` function (`query(fn, name)`), as these helpers need it. */
interface CachedQuery<Args extends unknown[], Value> {
  (...args: Args): Promise<Value>
  keyFor: (...args: Args) => string
}

function rawEntry(key: string): { value: unknown } | null {
  try {
    // `query.get` throws when the key was never read.
    const value: unknown = query.get(key)
    return { value }
  } catch {
    return null
  }
}

/**
 * The value a settled entry holds for these arguments, or undefined when
 * there is none or it has not resolved yet.
 */
export function cachedQueryValue<Args extends unknown[], Value>(
  fn: CachedQuery<Args, Value>,
  ...args: Args
): Value | undefined {
  const entry = rawEntry(fn.keyFor(...args))
  // SAFETY: the entry under `fn.keyFor(args)` only ever holds what `fn`
  // resolved with, or what `setQueryValue` stored with the same type.
  return entry?.value as Value | undefined
}

/** Whether the cache holds an entry for these arguments at all. */
export function hasQueryEntry<Args extends unknown[], Value>(
  fn: CachedQuery<Args, Value>,
  ...args: Args
): boolean {
  return rawEntry(fn.keyFor(...args)) !== null
}

/**
 * Replaces the value of an entry and tells the components reading it,
 * without a request: the router's `query.set` alone stores the value but
 * leaves mounted readers on the old one, and a non-forcing `revalidate`
 * re-runs them against the fresh entry.
 */
export function setQueryValue<Args extends unknown[], Value>(
  fn: CachedQuery<Args, Value>,
  args: Args,
  value: Value,
): void {
  const key = fn.keyFor(...args)
  query.set<unknown>(key, value)
  revalidate(key, false)
}
