import { createEffect, onSettled, type Accessor } from "solid-js"

import type { PlayerStore } from "./video-player-store"

/** Keep the controls visible while a menu is open or the viewer is interacting. */
export function useVideoChromeVisibility(
  store: PlayerStore,
  container: () => HTMLDivElement | undefined,
  isCoarsePointer: Accessor<boolean>,
  autoPlay: Accessor<boolean>,
) {
  let chromeHideTimer: number | null = null
  // The settings menu is anchored to the gear inside the bar, so hiding the
  // bar would slide the open menu with it. While pinned, nothing hides it.
  let chromePinned = false

  const setChromeVisible = (chromeVisible: boolean) => {
    if (!chromeVisible && chromePinned) return
    store.set({ chromeVisible })
  }

  const clearChromeHideTimer = () => {
    if (chromeHideTimer === null) return
    window.clearTimeout(chromeHideTimer)
    chromeHideTimer = null
  }

  const scheduleChromeHide = (coarse = isCoarsePointer()) => {
    clearChromeHideTimer()
    if (chromePinned) return
    chromeHideTimer = window.setTimeout(
      () => {
        chromeHideTimer = null
        if (!chromePinned) store.set({ chromeVisible: false })
      },
      coarse ? 2600 : 1600,
    )
  }

  // Pinning reveals the bar and holds it; unpinning resumes auto-hide the way
  // the pointer handlers would have: hide at once if the mouse already left
  // the player, otherwise count down again while playing.
  const setChromePinned = (pinned: boolean) => {
    if (chromePinned === pinned) return
    chromePinned = pinned
    if (pinned) {
      clearChromeHideTimer()
      store.set({ chromeVisible: true })
      return
    }
    if (!isCoarsePointer() && !container()?.matches(":hover")) {
      clearChromeHideTimer()
      store.set({ chromeVisible: false })
    } else if (store.get().playing) {
      scheduleChromeHide()
    }
  }

  onSettled(() => clearChromeHideTimer)

  createEffect(
    () => ({
      autoPlay: autoPlay(),
      coarse: isCoarsePointer(),
      playing: store.state.playing,
    }),
    ({ autoPlay, coarse, playing }) => {
      if (coarse && autoPlay) {
        clearChromeHideTimer()
        setChromeVisible(false)
      } else if (playing) {
        scheduleChromeHide(coarse)
      } else {
        clearChromeHideTimer()
        if (!coarse) setChromeVisible(true)
      }
    },
  )

  return {
    setChromeVisible,
    clearChromeHideTimer,
    setChromePinned,
    toggleTouchControls() {
      const next = !store.get().chromeVisible
      setChromeVisible(next)
      if (next) scheduleChromeHide()
      else clearChromeHideTimer()
    },
    handlePointerMove() {
      if (isCoarsePointer()) return
      setChromeVisible(true)
      if (store.get().playing) scheduleChromeHide()
    },
    handlePointerLeave() {
      if (isCoarsePointer()) return
      clearChromeHideTimer()
      setChromeVisible(false)
    },
  }
}

/** Calls `onFrame` on every animation frame while `active` is true. */
export function useFrameLoop(
  active: Accessor<boolean>,
  onFrame: () => void,
): void {
  createEffect(active, (on) => {
    if (!on) return
    let rafId = 0
    const tick = () => {
      onFrame()
      rafId = requestAnimationFrame(tick)
    }
    rafId = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(rafId)
  })
}
