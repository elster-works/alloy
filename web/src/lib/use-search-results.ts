import { createEffect, createSignal, type Accessor } from "solid-js"

type SearchState<T> = {
  /** The query `items` and `error` answer. */
  query: string
  items: readonly T[]
  error: unknown
}

/**
 * Runs `search` (a router `query`, so repeats come from its cache) for every
 * value of `query`, and keeps the answer in signals rather than an async
 * memo: a search box must not hand its pending state to a `<Loading>`
 * boundary, which would swap the input for a fallback on every keystroke.
 * Answers to superseded queries are dropped. With `keepPrevious`, the last
 * results stay while the next query loads.
 */
export function useSearchResults<T>(
  query: Accessor<string>,
  search: (query: string) => Promise<readonly T[]>,
  options: { keepPrevious?: boolean } = {},
) {
  const [state, setState] = createSignal<SearchState<T>>({
    query: "",
    items: [],
    error: null,
  })
  const [fetching, setFetching] = createSignal(false)

  createEffect(query, (q) => {
    let stale = false
    const finish = (items: readonly T[], error: unknown) => {
      if (stale) return
      setState({ query: q, items, error })
      setFetching(false)
    }
    setFetching(true)
    search(q).then(
      (items) => finish(items, null),
      (error: unknown) => finish([], error),
    )
    return () => {
      stale = true
    }
  })

  const current = () => state().query === query()
  return {
    items: () =>
      current() || (options.keepPrevious && query().trim())
        ? state().items
        : [],
    error: () => (current() ? (state().error ?? null) : null),
    fetching,
  }
}
