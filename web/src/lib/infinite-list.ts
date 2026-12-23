import { createMemo, createSignal, isPending, type Accessor } from "solid-js"

import { useChannel, type Channel } from "./channel"

/** One page of a v1 list: `{ items, nextCursor }` (api/README.md, "Lists"). */
interface Page<Item> {
  items: Item[]
  nextCursor?: string | null
}

/**
 * An in-place change to whatever lists hold the item with this id, or to
 * every loaded item that `update` returns a patch for (null leaves it).
 */
export type ListEdit<Item> =
  | { id: string; patch: Partial<Item> }
  | { id: string; remove: true }
  | { update: (item: Item) => Partial<Item> | null }

interface InfiniteListOptions<Item> {
  /**
   * Fetches one page: `null` for the first, then each `nextCursor`. The
   * first call runs in a memo, so whatever it reads (props, search params)
   * is an input: when one changes the list starts over from page one. Make
   * it a router `query` so the first page is shared, preloadable and
   * revalidated by key.
   */
  page: (cursor: string | null) => Promise<Page<Item>>
  /** Stable id of an item; duplicates across pages are dropped. */
  id: (item: Item) => string
  /** A channel of edits to apply in place (see `ListEdit`). */
  edits?: Channel<ListEdit<Item>>
}

export interface InfiniteList<Item> {
  /**
   * Every loaded item. Async until the first page lands: read it under a
   * `<Loading>`. A refetch keeps the old items on screen until the new first
   * page is in.
   */
  items: Accessor<Item[]>
  /** Whether a further page exists. Async like `items`. */
  hasMore: Accessor<boolean>
  /**
   * The first page is being fetched again (an input changed or its query
   * was revalidated) while the old items stay on screen. Show it (dimmed
   * grid, a spinner): without it the wait is invisible. Read it under the
   * same `<Loading>` as `items`.
   */
  refreshing: Accessor<boolean>
  /** A `loadMore` is in flight. */
  loadingMore: Accessor<boolean>
  /** Why the last `loadMore` failed, until the next one starts. */
  loadMoreError: Accessor<unknown>
  /** Appends the next page; concurrent calls share one request. */
  loadMore: () => Promise<void>
  /** Merges `changes` into the item with this id, wherever it is loaded. */
  patch: (id: string, changes: Partial<Item>) => void
}

/** A read's value, or undefined while it is pending or failed. */
function settled<T>(read: () => T): T | undefined {
  try {
    return read()
  } catch {
    return undefined
  }
}

/**
 * A first page owns its continuations, including pending requests and errors.
 * Replacing the first page detaches the old state. A late response can only
 * settle the request that started it, even when two filters share a cursor.
 */
function createPagination<Item>(
  head: Page<Item>,
  fetchPage: InfiniteListOptions<Item>["page"],
) {
  const [pages, setPages] = createSignal([head])
  const [loading, setLoading] = createSignal(false)
  const [error, setError] = createSignal<unknown>(null)
  let inflight: Promise<void> | null = null

  async function append(cursor: string) {
    setLoading(true)
    setError(null)
    try {
      const next = await fetchPage(cursor)
      // A repeated cursor would keep an in-view sentinel fetching forever.
      if (
        next.nextCursor &&
        pages().some((page) => page.nextCursor === next.nextCursor)
      )
        throw new Error("Repeated pagination cursor")
      setPages((previous) => [...previous, next])
    } catch (cause) {
      setError(cause)
    }
  }

  function loadMore() {
    if (inflight) return inflight
    const cursor = pages().at(-1)?.nextCursor
    if (!cursor) return Promise.resolve()
    inflight = append(cursor).finally(() => {
      // A filtered page may immediately request another. Release the
      // shared promise before telling reactive callers they can continue.
      inflight = null
      setLoading(false)
    })
    return inflight
  }

  return { pages, loading, error, loadMore }
}

export function createInfiniteList<Item>(
  options: InfiniteListOptions<Item>,
): InfiniteList<Item> {
  const first = createMemo(() => options.page(null))

  const pagination = createMemo(() => createPagination(first(), options.page))
  const pages = () => pagination().pages()
  const [edits, setEdits] = createSignal<{
    after: Page<Item>
    patches: ReadonlyMap<string, Partial<Item>>
    removed: ReadonlySet<string>
  } | null>(null)

  const items = createMemo(() => {
    const head = first()
    const edit = edits()
    const current = edit && edit.after === head ? edit : null
    const seen = new Set<string>()
    const result: Item[] = []
    for (const page of pages()) {
      for (const item of page.items) {
        const id = options.id(item)
        if (seen.has(id) || current?.removed.has(id)) continue
        seen.add(id)
        const patch = current?.patches.get(id)
        result.push(patch ? { ...item, ...patch } : item)
      }
    }
    return result
  })

  const hasMore = createMemo(() => Boolean(pages().at(-1)?.nextCursor))
  const refreshing = () => isPending(first)

  const edit = (
    update: (patches: Map<string, Partial<Item>>, removed: Set<string>) => void,
  ) => {
    // An edit applies on top of a loaded first page. While that page is
    // being fetched there is nothing to change, and the page that arrives
    // already reflects whatever the edit announced.
    const head = settled(first)
    if (!head) return
    setEdits((previous) => {
      const current = previous && previous.after === head ? previous : null
      const patches = new Map(current?.patches)
      const removed = new Set(current?.removed)
      update(patches, removed)
      return { after: head, patches, removed }
    })
  }

  const loadedIds = createMemo(() => {
    const ids = new Set<string>()
    for (const page of pages()) {
      for (const item of page.items) ids.add(options.id(item))
    }
    return ids
  })

  const patch = (id: string, changes: Partial<Item>) => {
    // Ignore global channel broadcasts for clips not present in this list so
    // background upload progress events don't recompute unrelated feeds.
    const ids = settled(loadedIds)
    if (ids && !ids.has(id)) return
    edit((patches) => {
      patches.set(id, { ...patches.get(id), ...changes })
    })
  }

  const remove = (id: string) => {
    const ids = settled(loadedIds)
    if (ids && !ids.has(id)) return
    edit((_patches, removed) => {
      removed.add(id)
    })
  }

  const updateAll = (change: (item: Item) => Partial<Item> | null) => {
    const changed: [string, Partial<Item>][] = []
    for (const item of settled(items) ?? []) {
      const next = change(item)
      if (next) changed.push([options.id(item), next])
    }
    if (changed.length === 0) return
    edit((patches) => {
      for (const [id, next] of changed) {
        patches.set(id, { ...patches.get(id), ...next })
      }
    })
  }

  if (options.edits) {
    useChannel(options.edits, (event) => {
      if ("update" in event) updateAll(event.update)
      else if ("remove" in event) remove(event.id)
      else patch(event.id, event.patch)
    })
  }

  return {
    items,
    hasMore,
    refreshing,
    loadingMore: () => pagination().loading(),
    loadMoreError: () => pagination().error(),
    loadMore: () => settled(pagination)?.loadMore() ?? Promise.resolve(),
    patch,
  }
}
