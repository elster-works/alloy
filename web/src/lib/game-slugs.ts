import { createSignal } from "solid-js"

/** The new slug of every game that got another one in this tab, by the old. */
const [moved, setMoved] = createSignal<ReadonlyMap<string, string>>(new Map())

/**
 * Call when a game may have been created with this slug, or changed to it
 * from `before`. Do it ahead of any refetch, so that an open page of the game
 * reads it under the new slug.
 */
export function noteGameSlug(slug: string, before?: string): void {
  if (before === slug) return
  setMoved((previous) => {
    if (!before && !previous.has(slug)) return previous
    const next = new Map(previous)
    if (before) next.set(before, slug)
    // From here on the slug means this game, also when an earlier one had it.
    next.delete(slug)
    return next
  })
}

/**
 * The slug to read a game with whose address has this one. Settings open over
 * a game's page, and the browser history keeps its old address.
 */
export function currentGameSlug(slug: string): string {
  let current = slug
  for (let next = moved().get(current); next; next = moved().get(current))
    current = next
  return current
}
