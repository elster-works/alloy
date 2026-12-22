import type { ListEdit } from "./infinite-list"

interface Page<Item> {
  items: Item[]
}

/**
 * Remembers list edits, to bring pages up to date that were read before them.
 * An edit reaches the lists that are mounted. Going back in history shows a
 * page from the router's cache, as it was when it was read.
 *
 *   const history = createEditHistory<Clip>()
 *   channel.subscribe(history.record)
 *   const getPage = query(() => history.read(() => api.listClips()), "clips")
 *   history.replay(await getPage())
 */
export function createEditHistory<Item extends { id: string }>() {
  // Counts edits. A page needs those numbered from its own number on.
  let next = 0
  const patches = new Map<string, { at: number; patch: Partial<Item> }[]>()
  const removed = new Map<string, number>()
  const updates: {
    at: number
    update: (item: Item) => Partial<Item> | null
  }[] = []
  const readAt = new WeakMap<Page<Item>, number>()

  return {
    record(edit: ListEdit<Item>): void {
      const at = next++
      if ("update" in edit) updates.push({ at, update: edit.update })
      else if ("remove" in edit) removed.set(edit.id, at)
      else {
        // An earlier patch adds nothing once a later one has all its fields.
        // Without this, every progress event of an encode would stay.
        const { id, patch } = edit
        const earlier = patches
          .get(id)
          ?.filter((entry) =>
            Object.keys(entry.patch).some((k) => !(k in patch)),
          )
        patches.set(id, [...(earlier ?? []), { at, patch }])
      }
    },

    /** Runs a page request and notes which edits its answer may not have. */
    async read<P extends Page<Item>>(request: () => Promise<P>): Promise<P> {
      const at = next
      const page = await request()
      readAt.set(page, at)
      return page
    },

    /** A page from `read` with every edit made since its request. */
    replay<P extends Page<Item>>(page: P): P {
      const since = readAt.get(page) ?? next
      if (since === next) return page
      const items: Item[] = []
      for (const read of page.items) {
        if ((removed.get(read.id) ?? -1) >= since) continue
        const item = { ...read }
        for (const { at, patch } of patches.get(read.id) ?? [])
          if (at >= since) Object.assign(item, patch)
        for (const { at, update } of updates)
          if (at >= since) Object.assign(item, update(item))
        items.push(item)
      }
      return { ...page, items }
    },
  }
}
