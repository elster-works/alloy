import type { JSX } from "@solidjs/web"
import { createSignal, onSettled } from "solid-js"

import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Slider } from "@/ui/components/slider"
import { MinusIcon, PlusIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

type ImageZoomOffset = { x: number; y: number }

/** Zoom and pan change together, so they live in one state. */
type ImageZoomView = { zoom: number; offset: ImageZoomOffset }

type Gesture = { distance: number; zoom: number }
type Drag = { id: number; x: number; y: number; offset: ImageZoomOffset }

type PanPointerEvent = PointerEvent & { currentTarget: HTMLElement }

/**
 * Zoom and pan for an image viewer. Put `viewportRef` on the clipping box
 * (it takes the wheel and pinch) and `contentRef` plus `style()` on the box
 * that scales; wire `startPan`/`movePan`/`endPan` to the viewport's pointer
 * events. `zoom` and `style` are accessors.
 */
export function useImageZoom(
  onPinchStart?: () => void,
  options: { plainWheel?: boolean } = {},
) {
  const [view, setView] = createSignal<ImageZoomView>({
    zoom: 1,
    offset: { x: 0, y: 0 },
  })
  let viewport: HTMLDivElement | undefined
  let content: HTMLDivElement | undefined
  // Gesture bookkeeping changes on every event and never renders.
  let pinching = false
  let gesture: Gesture | null = null
  let drag: Drag | null = null

  const zoom = () => view().zoom
  function changeZoom(next: number) {
    setView({ zoom: clampZoom(next), offset: { x: 0, y: 0 } })
  }

  function position(
    scale: number,
    x: number,
    y: number,
    width: number,
    height: number,
  ) {
    if (!content) return
    const shown = shownSize(content)
    const maxX = Math.max(0, (shown.width * scale - width) / 2)
    const maxY = Math.max(0, (shown.height * scale - height) / 2)
    setView({
      zoom: scale,
      offset: {
        x: Math.max(-maxX, Math.min(maxX, x)),
        y: Math.max(-maxY, Math.min(maxY, y)),
      },
    })
  }

  function zoomAt(next: number, clientX: number, clientY: number) {
    if (!viewport) return
    const rect = viewport.getBoundingClientRect()
    const { zoom, offset } = view()
    const target = clampZoom(next)
    const factor = target / zoom
    const x = clientX - rect.left - rect.width / 2
    const y = clientY - rect.top - rect.height / 2
    position(
      target,
      x - (x - offset.x) * factor,
      y - (y - offset.y) * factor,
      rect.width,
      rect.height,
    )
  }

  const wheel = (event: WheelEvent) => {
    if (!event.ctrlKey && !options.plainWheel) return
    event.preventDefault()
    // A trackpad pinch arrives as Ctrl+wheel in small steps; a mouse wheel
    // notch is ~100px, so it gets a gentler rate (about 1.2× a notch).
    const rate = event.ctrlKey ? 0.01 : 0.002
    zoomAt(
      zoom() * Math.exp(-event.deltaY * rate),
      event.clientX,
      event.clientY,
    )
  }
  const touch = (event: TouchEvent) => {
    if (event.touches.length !== 2) return
    event.preventDefault()
    const [a, b] = Array.from(event.touches)
    if (!a || !b) return
    const distance = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
    if (!gesture) {
      gesture = { distance: Math.max(1, distance), zoom: zoom() }
      pinching = true
      drag = null
      onPinchStart?.()
    }
    zoomAt(
      (gesture.zoom * distance) / gesture.distance,
      (a.clientX + b.clientX) / 2,
      (a.clientY + b.clientY) / 2,
    )
  }
  const touchEnd = (event: TouchEvent) => {
    if (event.touches.length < 2) gesture = null
    if (event.touches.length === 0) pinching = false
  }

  // Non-passive, so the browser doesn't zoom or scroll the page as well.
  onSettled(() => {
    const node = viewport
    if (!node) return
    const events = new AbortController()
    const { signal } = events
    const active = { passive: false, signal }
    node.addEventListener("wheel", wheel, active)
    node.addEventListener("touchstart", touch, active)
    node.addEventListener("touchmove", touch, active)
    node.addEventListener("touchend", touchEnd, { signal })
    node.addEventListener("touchcancel", touchEnd, { signal })
    return () => events.abort()
  })

  return {
    zoom,
    changeZoom,
    /** Zooms to 2.5× on the point, or back to fit when already zoomed. */
    toggleZoomAt: (clientX: number, clientY: number) => {
      if (zoom() > 1) changeZoom(1)
      else zoomAt(2.5, clientX, clientY)
    },
    viewportRef: (element: HTMLDivElement) => {
      viewport = element
    },
    contentRef: (element: HTMLDivElement) => {
      content = element
    },
    style: (): JSX.CSSProperties => {
      const { zoom: scale, offset } = view()
      return {
        transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})`,
      }
    },
    startPan: (event: PanPointerEvent) => {
      if (pinching) return
      const { zoom, offset } = view()
      if (zoom === 1 || (event.button !== 0 && event.button !== 1)) return
      event.preventDefault()
      drag = { id: event.pointerId, x: event.clientX, y: event.clientY, offset }
      event.currentTarget.setPointerCapture(event.pointerId)
    },
    movePan: (event: PanPointerEvent) => {
      const start = drag
      if (!start || start.id !== event.pointerId || !viewport) return
      position(
        zoom(),
        start.offset.x + event.clientX - start.x,
        start.offset.y + event.clientY - start.y,
        viewport.clientWidth,
        viewport.clientHeight,
      )
    },
    endPan: (event: PanPointerEvent) => {
      if (drag?.id !== event.pointerId) return
      drag = null
      if (event.currentTarget.hasPointerCapture(event.pointerId))
        event.currentTarget.releasePointerCapture(event.pointerId)
    },
  }
}

function clampZoom(value: number) {
  return Math.max(1, Math.min(4, value))
}

/**
 * The size of what's actually visible in `content`: an `object-contain` image
 * leaves bands that panning shouldn't reach, so its fitted box counts, not
 * the box around it.
 */
function shownSize(content: HTMLDivElement) {
  const box = { width: content.offsetWidth, height: content.offsetHeight }
  const image = content.querySelector("img")
  if (!image || !image.naturalWidth || !image.naturalHeight) return box
  const scale = Math.min(
    box.width / image.naturalWidth,
    box.height / image.naturalHeight,
  )
  return {
    width: image.naturalWidth * scale,
    height: image.naturalHeight * scale,
  }
}

export function ImageZoomControls(props: {
  zoom: number
  onChange: (zoom: number) => void
  disabled?: boolean
  floating?: boolean
}) {
  return (
    <div
      role="group"
      aria-label={t("Zoom")}
      class={cn(
        "flex shrink-0 items-center gap-1",
        props.floating &&
          "rounded-full border border-white/15 bg-black px-2 py-1 text-white shadow-lg",
      )}
    >
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t("Zoom out")}
        disabled={props.disabled || props.zoom <= 1}
        onClick={() => props.onChange(props.zoom - 0.25)}
      >
        <MinusIcon />
      </Button>
      <div class="w-20 sm:w-24">
        <Slider
          aria-label={t("Zoom")}
          min={1}
          max={4}
          step={0.05}
          value={[props.zoom]}
          disabled={props.disabled}
          size="touch"
          onValueChange={(value: number | number[]) =>
            props.onChange(Array.isArray(value) ? (value[0] ?? 1) : value)
          }
        />
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t("Zoom in")}
        disabled={props.disabled || props.zoom >= 4}
        onClick={() => props.onChange(props.zoom + 0.25)}
      >
        <PlusIcon />
      </Button>
      <Button
        variant="ghost"
        size="sm"
        class="w-14 px-1 font-mono text-xs tabular-nums"
        aria-label={t("Fit image")}
        title={t("Fit image")}
        disabled={props.disabled}
        onClick={() => props.onChange(1)}
      >
        {Math.round(props.zoom * 100)}%
      </Button>
    </div>
  )
}
