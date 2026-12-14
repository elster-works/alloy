import { createEffect, onSettled, type Accessor } from "solid-js"

/** Share of the page height a slow drag must travel to turn the page. */
const COMMIT_FRACTION = 0.2
/** Release speed, in px/ms, at which a short flick turns the page. */
const FLICK_VELOCITY = 0.35
/** A release this long after the last move carries no flick speed. */
const FLICK_STALE_MS = 80
/** Travel before a touch commits to paging or to a sideways gesture. */
const AXIS_LOCK_PX = 10
/** Drag damping past the first or last entry. */
const EDGE_RESISTANCE = 0.25
const SETTLE_MS = 280
const SETTLE_EASING = "cubic-bezier(0.22, 1, 0.36, 1)"
/** Gives up on a page turn whose navigation never swapped the page. */
const PAGE_SWAP_TIMEOUT_MS = 1500

type Drag = {
  id: number
  startX: number
  startY: number
  axis: "pending" | "y" | "x"
  lastY: number
  lastT: number
  /** Smoothed finger speed in px/ms; negative is upward. */
  velocity: number
}

function findTouch(list: TouchList, id: number) {
  for (let index = 0; index < list.length; index++) {
    const touch = list.item(index)
    if (touch?.identifier === id) return touch
  }
  return null
}

function prefersReducedMotion(): boolean {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches
}

/**
 * Feed-style vertical paging for a full-screen viewer: the page follows the
 * finger, a long drag or a flick turns it, and anything short of that springs
 * back. Neighbours render above and below the track, so the next entry slides
 * in under the finger. Touches inside `[data-zoomed]` belong to that element,
 * and touches in portaled sheets and dialogs are ignored.
 *
 * Put `viewerRef` on the element that takes the gesture and `trackRef` on the
 * element that moves. The touch listeners are passive (the viewer is
 * `touch-none`, so nothing has to be prevented), and drag moves write the
 * track's transform at most once per animation frame.
 *
 * `pageKey` identifies the page on screen; when it changes the track snaps
 * back to rest in the same frame, so the new page replaces the neighbour that
 * slid in without a jump.
 */
export function useVerticalPaging<T>(options: {
  prev: Accessor<T | null>
  next: Accessor<T | null>
  onPage: (target: T) => void
  pageKey: Accessor<string>
}) {
  let track: HTMLDivElement | undefined
  let viewer: HTMLElement | undefined
  let drag: Drag | null = null
  let settling = false
  let timer: number | null = null
  let frame: number | null = null
  let pendingOffset = 0

  const clearTimer = () => {
    if (timer === null) return
    window.clearTimeout(timer)
    timer = null
  }

  const cancelFrame = () => {
    if (frame === null) return
    window.cancelAnimationFrame(frame)
    frame = null
  }

  const place = (offset: number, animate: boolean) => {
    cancelFrame()
    if (!track) return
    track.style.transition = animate
      ? `transform ${SETTLE_MS}ms ${SETTLE_EASING}`
      : "none"
    track.style.transform = offset === 0 ? "" : `translate3d(0, ${offset}px, 0)`
  }

  // Touch moves can arrive faster than the display refreshes; only the
  // latest offset of a frame is written.
  const placeNextFrame = (offset: number) => {
    pendingOffset = offset
    if (frame !== null) return
    frame = window.requestAnimationFrame(() => {
      frame = null
      place(pendingOffset, false)
    })
  }

  const settle = (offset: number, onDone?: () => void) => {
    clearTimer()
    if (prefersReducedMotion()) {
      place(offset, false)
      onDone?.()
      return
    }
    place(offset, true)
    timer = window.setTimeout(() => {
      timer = null
      onDone?.()
    }, SETTLE_MS)
  }

  createEffect(options.pageKey, () => {
    clearTimer()
    settling = false
    drag = null
    place(0, false)
  })

  const turnPage = (target: T, offset: number) => {
    settling = true
    settle(offset, () => {
      options.onPage(target)
      // A navigation that never lands would leave the neighbour on screen.
      timer = window.setTimeout(() => {
        timer = null
        if (!settling) return
        settling = false
        place(0, false)
      }, PAGE_SWAP_TIMEOUT_MS)
    })
  }

  const springBack = () => {
    const current = drag
    drag = null
    if (current?.axis === "y") settle(0)
  }

  const onTouchStart = (event: TouchEvent) => {
    if (settling) return
    if (event.touches.length !== 1) {
      springBack()
      return
    }
    // Sheets and dialogs opened from the page are portaled out of it, but a
    // drag inside one must never move the page behind it.
    const target = event.target
    if (
      !(target instanceof Node) ||
      !viewer?.contains(target) ||
      (target instanceof Element && target.closest("[data-zoomed]"))
    ) {
      return
    }
    const touch = event.touches.item(0)
    if (!touch) return
    drag = {
      id: touch.identifier,
      startX: touch.clientX,
      startY: touch.clientY,
      axis: "pending",
      lastY: touch.clientY,
      lastT: event.timeStamp,
      velocity: 0,
    }
  }

  const onTouchMove = (event: TouchEvent) => {
    if (!drag) return
    const touch = findTouch(event.touches, drag.id)
    if (!touch) return
    const dx = touch.clientX - drag.startX
    const dy = touch.clientY - drag.startY
    if (drag.axis === "pending") {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < AXIS_LOCK_PX) return
      drag.axis = Math.abs(dy) > Math.abs(dx) ? "y" : "x"
    }
    if (drag.axis !== "y") return

    const dt = event.timeStamp - drag.lastT
    if (dt > 0) {
      const sample = (touch.clientY - drag.lastY) / dt
      drag.velocity = drag.velocity * 0.4 + sample * 0.6
    }
    drag.lastY = touch.clientY
    drag.lastT = event.timeStamp

    const blocked =
      (dy < 0 && options.next() === null) || (dy > 0 && options.prev() === null)
    placeNextFrame(blocked ? dy * EDGE_RESISTANCE : dy)
  }

  const onTouchEnd = (event: TouchEvent) => {
    const current = drag
    if (!current) return
    const touch = findTouch(event.changedTouches, current.id)
    if (!touch) return
    drag = null
    if (current.axis !== "y") return

    const height = track?.clientHeight ?? window.innerHeight
    const dy = touch.clientY - current.startY
    const velocity =
      event.timeStamp - current.lastT > FLICK_STALE_MS ? 0 : current.velocity
    const target = dy < 0 ? options.next() : options.prev()
    const flicked =
      Math.abs(velocity) >= FLICK_VELOCITY &&
      Math.sign(velocity) === Math.sign(dy)
    // A drag pulled back against its direction cancels, however far it went.
    const reversed =
      Math.abs(velocity) >= FLICK_VELOCITY &&
      Math.sign(velocity) !== Math.sign(dy)
    if (
      target !== null &&
      !reversed &&
      (flicked || Math.abs(dy) >= height * COMMIT_FRACTION)
    ) {
      turnPage(target, dy < 0 ? -height : height)
      return
    }
    settle(0)
  }

  onSettled(() => {
    const element = viewer
    if (!element) return
    const touches = new AbortController()
    const passive = { passive: true, signal: touches.signal }
    element.addEventListener("touchstart", onTouchStart, passive)
    element.addEventListener("touchmove", onTouchMove, passive)
    element.addEventListener("touchend", onTouchEnd, passive)
    element.addEventListener("touchcancel", springBack, passive)
    return () => {
      touches.abort()
      clearTimer()
      cancelFrame()
    }
  })

  return {
    viewerRef: (element: HTMLElement) => {
      viewer = element
    },
    trackRef: (element: HTMLDivElement) => {
      track = element
    },
  }
}
