import { createEffect, createMemo, type Accessor } from "solid-js"

/**
 * Focus inside the clip viewer. Returns what takes focus as the viewer
 * opens: the clip's player, so its shortcuts work at once, or the media's own
 * box for a screenshot or a clip that has nothing to play yet.
 *
 * Stepping to another clip replaces the player, and focus with it. The new
 * player takes focus back, unless something outside it (the arrow beside the
 * sheet, a menu) still holds focus.
 */
export function useViewerFocus(
  clipId: Accessor<string>,
  media: () => HTMLElement | undefined,
): () => HTMLElement | null {
  const target = () => {
    const box = media()
    return (
      box?.querySelector<HTMLElement>("[data-slot='video-player']") ??
      box ??
      null
    )
  }
  // The memo keeps it to another clip: an effect also runs when the same
  // clip's row was only refreshed.
  createEffect(createMemo(clipId), () => {
    const focused = document.activeElement
    const box = media()
    // On a phone's viewer the player loads after the dialog took the focus,
    // so the dialog around it doesn't count as holding on to it.
    if (
      focused &&
      focused !== document.body &&
      !(box && focused !== box && focused.contains(box))
    )
      return
    target()?.focus({ preventScroll: true })
  })
  return target
}
