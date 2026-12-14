import { createSignal } from "solid-js"

const SEARCH_DEBOUNCE_MS = 180

const [query, setQuerySignal] = createSignal("")
/** `query` once it has held still for {@link SEARCH_DEBOUNCE_MS}. */
const [debouncedQuery, setDebouncedQuery] = createSignal("")
const [open, setOpenSignal] = createSignal(false)

let debounceTimer: ReturnType<typeof setTimeout> | undefined

function updateQuery(next: string, nextOpen?: boolean) {
  setQuerySignal(next)
  if (nextOpen !== undefined) setOpenSignal(nextOpen)
  clearTimeout(debounceTimer)
  debounceTimer = setTimeout(() => setDebouncedQuery(next), SEARCH_DEBOUNCE_MS)
}

/** Shared by the header and the library, reset on app shell unmount. */
export const appSearch = {
  query,
  open,
  setQuery: (next: string) =>
    updateQuery(next, next.length > 0 ? true : undefined),
  clear: () => updateQuery("", false),
  setOpen: setOpenSignal,
  reset: () => {
    clearTimeout(debounceTimer)
    setQuerySignal("")
    setDebouncedQuery("")
    setOpenSignal(false)
  },
}

export const deferredSearchQuery = () => debouncedQuery().trim()
