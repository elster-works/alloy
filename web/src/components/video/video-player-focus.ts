import { createSignal } from "solid-js"

import { useEventListener } from "@/ui/hooks/use-event-listener"

/**
 * Whether the player shows its focus ring: only once Tab has moved focus onto
 * it, and until focus leaves it or the pointer is used.
 *
 * `:focus-visible` is too eager for a surface this large. After a click it
 * still turns on with the first key press, a shortcut or the Super key of a
 * workspace switch included, and another click doesn't turn it off.
 */
export function usePlayerFocusRing() {
  const [visible, setVisible] = createSignal(false)
  let tabbing = false

  useEventListener(
    window,
    "keydown",
    (event) => {
      tabbing =
        event.key === "Tab" && !event.altKey && !event.ctrlKey && !event.metaKey
    },
    true,
  )
  useEventListener(window, "keyup", () => (tabbing = false), true)
  useEventListener(window, "blur", () => (tabbing = false))
  useEventListener(
    window,
    "pointerdown",
    () => {
      tabbing = false
      setVisible(false)
    },
    true,
  )

  return {
    visible,
    onFocus: () => {
      if (tabbing) setVisible(true)
    },
    onBlur: (event: FocusEvent) => {
      // Leaving the window blurs the player too, but it stays the active
      // element and gets focus back with the window.
      if (document.activeElement !== event.currentTarget) setVisible(false)
    },
  }
}
