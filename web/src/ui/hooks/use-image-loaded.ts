import { createMemo, createSignal, type Accessor } from "solid-js"

import { createMediaCache } from "@/lib/media-cache"

const loaded = createMediaCache<"loaded">(256)

/**
 * Tracks whether the <img> rendering `src` has a decoded frame, so a
 * placeholder underneath can fade out. The state is scoped to the current
 * src, while a module-level loaded-src cache lets already-painted images
 * remount without flashing their placeholder.
 */
export function useImageLoaded(src: Accessor<string | null | undefined>) {
  const [state, setState] = createSignal<{
    src: string
    status: "loaded" | "error"
  } | null>(null)

  const status = createMemo(() => {
    const value = src()
    if (!value) return "idle"
    const current = state()
    return current?.src === value
      ? current.status
      : (loaded.get(value) ?? "loading")
  })

  function record(
    value: string | null | undefined,
    status: "loaded" | "error",
  ) {
    if (value && status === "loaded") loaded.set(value, status)
    setState(value ? { src: value, status } : null)
  }

  // A cached image can be complete before `load` would fire. The ref runs
  // while the element is being created, so look once that work is done.
  const ref = (img: HTMLImageElement) => {
    queueMicrotask(() => {
      // `src` may derive from a read that is being fetched again; the
      // image's own `load` event covers that case.
      let value: string | null | undefined
      try {
        value = src()
      } catch {
        return
      }
      if (!value || !img.complete || img.naturalWidth <= 0) return
      if (img.currentSrc && img.getAttribute("src") !== value) return
      record(value, "loaded")
    })
  }

  return {
    ref,
    status,
    loaded: () => status() === "loaded",
    markLoaded: () => record(src(), "loaded"),
    markError: () => record(src(), "error"),
  }
}
