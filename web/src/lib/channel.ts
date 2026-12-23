import { onSettled } from "solid-js"

/**
 * A tiny typed event channel: one module emits, any number of mounted
 * components listen. The house use is keeping live lists in step with a
 * write, without refetching them (see `createInfiniteList`'s `edits`):
 *
 *   // lib/clip-edits.ts
 *   export const clipListEdits = createChannel<ListEdit<ClipRow>>()
 *   // after a like succeeds
 *   clipListEdits.emit({ id, patch: { viewerHasLiked: true, likeCount } })
 */
export interface Channel<T> {
  emit(event: T): void
  /** Returns the unsubscribe function. */
  subscribe(listener: (event: T) => void): () => void
}

export function createChannel<T>(): Channel<T> {
  const listeners = new Set<(event: T) => void>()
  return {
    emit(event) {
      for (const listener of listeners) listener(event)
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
}

/** Listens to `channel` for as long as the calling component is mounted. */
export function useChannel<T>(
  channel: Channel<T>,
  listener: (event: T) => void,
): void {
  onSettled(() => channel.subscribe(listener))
}
