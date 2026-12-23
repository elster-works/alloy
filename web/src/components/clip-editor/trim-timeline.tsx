import {
  createEffect,
  createMemo,
  createSignal,
  For,
  onSettled,
  Show,
} from "solid-js"

import { useElementSize } from "@/components/media/use-element-size"
import {
  WaveformCanvas,
  WaveformStatus,
} from "@/components/media/waveform-canvas"
import { t } from "@/i18n"
import type { FilmstripFrame } from "@/lib/media-filmstrip"
import { formatTrimMs } from "@/lib/media-time"
import type { MediaWaveformState } from "@/lib/media-waveform"
import { ShrinkIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { TrimHandles } from "./trim-handle"
import type { TrimPlayback } from "./use-trim-playback"

/** Grab bars sit outside the kept range; the track leaves room for both. */
const HANDLE_WIDTH_PX = 16
const FRAME_LANE_PX = 48
const WAVE_LANE_PX = 20
/** Width of one filmstrip tile: narrow crops, like a phone's photo trimmer. */
const TILE_WIDTH_PX = 30
/** Ceiling on the time scale: ~1px per 2.5ms, finer than a 60fps frame. */
const MAX_ZOOM_PX_PER_MS = 0.4
/** A drag this close to a zoomed track's edge scrolls the view. */
const EDGE_SCROLL_ZONE_PX = 32
/** View travel per frame at the very edge of the scroll zone. */
const EDGE_SCROLL_MAX_PX = 10
/** Fraction of the view kept behind the playhead when the view follows it. */
const FOLLOW_LEAD = 0.1
/** Travel before a finger on the strip starts scrubbing. */
const SCRUB_SLOP_PX = 4

type View = {
  /** Zoom relative to the whole clip fitting the track; 1 is fully out. */
  scale: number
  /** Source time at the track's left edge. */
  startMs: number
}

type Gesture =
  | {
      kind: "scrub"
      pointerId: number
      clientX: number
      startX: number
      /**
       * Not yet past the slop. A pinch starts with one finger, so the strip
       * waits for movement, or a lift (a tap), before it seeks and pauses.
       */
      pending: boolean
    }
  | {
      kind: "handle"
      pointerId: number
      edge: "start" | "end"
      /** Finger distance from the cut point, kept for the whole drag. */
      grabOffsetPx: number
      clientX: number
    }
  | {
      kind: "pinch"
      startDistance: number
      startScale: number
      /** Source time under the pinch midpoint when it began. */
      anchorMs: number
    }

type ViewportPointerEvent = PointerEvent & { currentTarget: HTMLDivElement }

const px = (value: number) => `${value}px`

/**
 * Touch trimmer in the shape phone photo editors use: the whole clip fits the
 * width as a filmstrip over its waveform, the kept range is framed by two grab
 * bars outside it, and the cut-away ends are dimmed. Dragging a bar moves that
 * cut while the (paused) player shows its frame; dragging anywhere else
 * scrubs. Pinching zooms the time scale for frame-level cuts, and a zoomed
 * view scrolls when a drag reaches its edge.
 */
export function TrimTimeline(props: {
  /** Audio peak data for the source media. */
  waveform: MediaWaveformState
  /** Video frames across the source, in time order; may still be filling. */
  frames: FilmstripFrame[]
  /** No frames are coming (no playable source); the waveform takes the strip. */
  framesUnavailable?: boolean
  playback: TrimPlayback
}) {
  const durationMs = () => props.playback.durationMs()
  const startMs = () => props.playback.trim().startMs
  const endMs = () => props.playback.trim().endMs
  let viewport: HTMLDivElement | undefined
  let playhead: HTMLDivElement | undefined
  // Gesture bookkeeping changes on every pointer event and never renders.
  let gesture: Gesture | null = null
  const pointers = new Map<number, { x: number; y: number }>()
  const size = useElementSize(() => viewport)
  const [view, setView] = createSignal<View>({ scale: 1, startMs: 0 })
  const [activeEdge, setActiveEdge] = createSignal<"start" | "end" | null>(null)
  const [gesturing, setGesturing] = createSignal(false)

  const trackWidth = createMemo(() =>
    Math.max(0, size().width - HANDLE_WIDTH_PX * 2),
  )
  const ready = createMemo(() => trackWidth() > 0 && durationMs() > 0)
  const fitPxPerMs = () => (ready() ? trackWidth() / durationMs() : 0)
  const maxScale = () =>
    ready() ? Math.max(1, MAX_ZOOM_PX_PER_MS / fitPxPerMs()) : 1
  const pxPerMs = () => fitPxPerMs() * view().scale
  const spanMs = () => (ready() ? durationMs() / view().scale : 0)
  const zoomed = createMemo(() => view().scale > 1.001)

  const clampView = (next: View): View => {
    const scale = Math.min(maxScale(), Math.max(1, next.scale))
    const span = durationMs() / scale
    return {
      scale,
      startMs: Math.min(Math.max(0, next.startMs), durationMs() - span),
    }
  }

  /** Viewport x of a source time; the track starts after the start bar. */
  const xOf = (ms: number) =>
    HANDLE_WIDTH_PX + (ms - view().startMs) * pxPerMs()
  const msAt = (clientX: number, at: View = view()) => {
    const left = viewport?.getBoundingClientRect().left ?? 0
    const scale = fitPxPerMs() * at.scale
    return at.startMs + (clientX - left - HANDLE_WIDTH_PX) / scale
  }

  // The playhead moves every animation frame while playing; it is positioned
  // straight from the store so the strip doesn't re-render at 60fps. Only a
  // moving playhead (playback, nudges) drags a zoomed view along; a layout
  // change after the user pinched elsewhere leaves their view alone.
  // Everything the playhead's position depends on, read in one tracked place
  // so the placement itself never reads reactive state from an effect.
  const layout = createMemo(() => ({
    ready: ready(),
    view: view(),
    trackWidth: trackWidth(),
    pxPerMs: pxPerMs(),
    spanMs: spanMs(),
    zoomed: zoomed(),
  }))
  const placePlayhead = (at: ReturnType<typeof layout>, follow: boolean) => {
    if (!playhead || !at.ready) return
    const currentMs = props.playback.getCurrentMs()
    const x = HANDLE_WIDTH_PX + (currentMs - at.view.startMs) * at.pxPerMs
    playhead.style.transform = `translateX(${x}px)`
    playhead.style.opacity =
      x < HANDLE_WIDTH_PX - 1 || x > HANDLE_WIDTH_PX + at.trackWidth + 1
        ? "0"
        : "1"
    // A zoomed view pages along with playback instead of losing the playhead.
    if (
      follow &&
      at.zoomed &&
      gesture === null &&
      (currentMs < at.view.startMs || currentMs > at.view.startMs + at.spanMs)
    ) {
      setView(
        clampView({
          ...at.view,
          startMs: currentMs - at.spanMs * FOLLOW_LEAD,
        }),
      )
    }
  }
  createEffect(layout, (at) => placePlayhead(at, false))
  createEffect(
    () => props.playback.subscribeCurrentMs,
    (subscribe) => subscribe(() => placePlayhead(layout(), true)),
  )

  const applyDrag = (current: Gesture, at: View) => {
    if (current.kind === "scrub") {
      props.playback.scrub(msAt(current.clientX, at))
    } else if (current.kind === "handle") {
      props.playback.adjustTrim(
        current.edge,
        msAt(current.clientX - current.grabOffsetPx, at),
      )
    }
  }

  // While a drag rests in a zoomed track's edge zone, keep scrolling the view
  // and re-apply the drag, so a cut can be carried past what's on screen.
  const edgeScroll = () => {
    const current = gesture
    const rect = viewport?.getBoundingClientRect()
    if (!current || current.kind === "pinch" || !rect || !zoomed()) return
    if (current.kind === "scrub" && current.pending) return
    const trackLeft = rect.left + HANDLE_WIDTH_PX
    const trackRight = trackLeft + trackWidth()
    const x = current.clientX
    const depth =
      x < trackLeft + EDGE_SCROLL_ZONE_PX
        ? -(trackLeft + EDGE_SCROLL_ZONE_PX - x) / EDGE_SCROLL_ZONE_PX
        : x > trackRight - EDGE_SCROLL_ZONE_PX
          ? (x - (trackRight - EDGE_SCROLL_ZONE_PX)) / EDGE_SCROLL_ZONE_PX
          : 0
    if (depth === 0) return
    const shift =
      (Math.max(-1, Math.min(1, depth)) * EDGE_SCROLL_MAX_PX) / pxPerMs()
    const before = view()
    const next = clampView({ ...before, startMs: before.startMs + shift })
    if (next.startMs === before.startMs) return
    setView(next)
    applyDrag(current, next)
  }
  createEffect(
    () => gesturing() && zoomed(),
    (on) => {
      if (!on) return
      let frame = requestAnimationFrame(function tick() {
        edgeScroll()
        frame = requestAnimationFrame(tick)
      })
      return () => cancelAnimationFrame(frame)
    },
  )

  // A trackpad pinch (reported as ctrl+wheel) zooms around the pointer;
  // horizontal wheel pans a zoomed view. Vertical wheel still scrolls the page.
  const onWheel = (event: WheelEvent) => {
    if (!ready()) return
    const current = view()
    if (event.ctrlKey || event.metaKey) {
      event.preventDefault()
      const anchorMs = msAt(event.clientX)
      const scale = current.scale * Math.exp(-event.deltaY / 240)
      const left = viewport?.getBoundingClientRect().left ?? 0
      const offsetPx = event.clientX - left - HANDLE_WIDTH_PX
      setView(
        clampView({
          scale,
          startMs: anchorMs - offsetPx / (fitPxPerMs() * scale),
        }),
      )
      return
    }
    if (!zoomed() || Math.abs(event.deltaX) <= Math.abs(event.deltaY)) return
    event.preventDefault()
    setView(
      clampView({
        ...current,
        startMs: current.startMs + event.deltaX / pxPerMs(),
      }),
    )
  }
  // Non-passive, so a pinch or pan can keep the page from zooming/scrolling.
  onSettled(() => {
    const node = viewport
    if (!node) return
    node.addEventListener("wheel", onWheel, { passive: false })
    return () => node.removeEventListener("wheel", onWheel)
  })

  const startPinch = () => {
    const [first, second] = [...pointers.values()]
    if (!first || !second) return
    const midX = (first.x + second.x) / 2
    gesture = {
      kind: "pinch",
      startDistance: Math.max(
        1,
        Math.hypot(first.x - second.x, first.y - second.y),
      ),
      startScale: view().scale,
      anchorMs: msAt(midX),
    }
    setActiveEdge(null)
  }

  const onPointerDown = (e: ViewportPointerEvent) => {
    if (!ready() || e.button !== 0) return
    e.currentTarget.setPointerCapture(e.pointerId)
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
    setGesturing(true)

    if (pointers.size === 2) {
      startPinch()
      return
    }
    if (pointers.size > 2) return

    const handleEl =
      e.target instanceof Element
        ? e.target.closest<HTMLElement>("[data-trim-handle]")
        : null
    if (handleEl) {
      const edge = handleEl.dataset.trimHandle === "start" ? "start" : "end"
      gesture = {
        kind: "handle",
        pointerId: e.pointerId,
        edge,
        grabOffsetPx:
          e.clientX -
          ((viewport?.getBoundingClientRect().left ?? 0) +
            xOf(edge === "start" ? startMs() : endMs())),
        clientX: e.clientX,
      }
      setActiveEdge(edge)
      return
    }
    gesture = {
      kind: "scrub",
      pointerId: e.pointerId,
      clientX: e.clientX,
      startX: e.clientX,
      pending: true,
    }
  }

  const onPointerMove = (e: ViewportPointerEvent) => {
    if (!pointers.has(e.pointerId)) return
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
    const current = gesture
    if (!current) return

    if (current.kind === "pinch") {
      const [first, second] = [...pointers.values()]
      if (!first || !second) return
      const distance = Math.max(
        1,
        Math.hypot(first.x - second.x, first.y - second.y),
      )
      const scale = Math.min(
        maxScale(),
        Math.max(1, current.startScale * (distance / current.startDistance)),
      )
      // Keep the moment under the fingers there, so pinching also pans.
      const left = viewport?.getBoundingClientRect().left ?? 0
      const midX = (first.x + second.x) / 2 - left - HANDLE_WIDTH_PX
      setView(
        clampView({
          scale,
          startMs: current.anchorMs - midX / (fitPxPerMs() * scale),
        }),
      )
      return
    }

    if (current.pointerId !== e.pointerId) return
    current.clientX = e.clientX
    if (current.kind === "scrub" && current.pending) {
      if (Math.abs(e.clientX - current.startX) < SCRUB_SLOP_PX) return
      current.pending = false
    }
    applyDrag(current, view())
  }

  const finishPointer = (e: ViewportPointerEvent) => {
    pointers.delete(e.pointerId)
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
    const current = gesture
    if (current?.kind === "pinch") {
      // The finger left over from a pinch does nothing until it lifts too,
      // rather than scrubbing the playhead to wherever it rests.
      gesture = null
    } else if (current && current.pointerId === e.pointerId) {
      // A tap on the strip seeks there.
      if (
        current.kind === "scrub" &&
        current.pending &&
        e.type === "pointerup"
      ) {
        applyDrag(current, view())
      }
      gesture = null
      setActiveEdge(null)
    }
    if (pointers.size === 0) {
      gesture = null
      setGesturing(false)
      setActiveEdge(null)
    }
  }

  const viewEndMs = () => view().startMs + spanMs()
  const startX = () => xOf(startMs())
  const endX = () => xOf(endMs())

  return (
    <div class="flex flex-col gap-2">
      <div class="flex items-center gap-2 px-1 font-mono text-xs tabular-nums">
        <span
          class={cn(
            "transition-colors",
            activeEdge() === "start"
              ? "text-foreground"
              : "text-foreground-muted",
          )}
        >
          {formatTrimMs(startMs())}
        </span>
        <span class="text-foreground mx-auto font-sans text-sm font-semibold">
          {formatTrimMs(endMs() - startMs())}
        </span>
        <Show when={zoomed()}>
          <button
            type="button"
            class="text-foreground-muted hover:text-foreground border-border bg-surface-raised inline-flex h-6 items-center gap-1 rounded-full border px-2 font-sans text-[11px] font-semibold"
            aria-label={t("Show the whole clip")}
            onClick={() => setView({ scale: 1, startMs: 0 })}
          >
            <ShrinkIcon class="size-3" />
            {`${view().scale.toFixed(1)}×`}
          </button>
        </Show>
        <span
          class={cn(
            "transition-colors",
            activeEdge() === "end"
              ? "text-foreground"
              : "text-foreground-muted",
          )}
        >
          {formatTrimMs(endMs())}
        </span>
      </div>

      <div
        ref={(element) => (viewport = element)}
        class="relative touch-none overflow-hidden select-none"
        style={{ height: px(FRAME_LANE_PX + WAVE_LANE_PX) }}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={finishPointer}
        onPointerCancel={finishPointer}
      >
        {/* Media lanes, clipped to the track between the two bar gutters. */}
        <div
          class="bg-surface-sunken absolute inset-y-0 overflow-hidden rounded-xs"
          style={{ left: px(HANDLE_WIDTH_PX), width: px(trackWidth()) }}
        >
          <Show when={ready()}>
            <FilmstripTiles
              frames={props.frames}
              viewStartMs={view().startMs}
              viewEndMs={viewEndMs()}
              pxPerMs={pxPerMs()}
            />
          </Show>
          <div
            class="bg-surface absolute inset-x-0 bottom-0"
            style={{
              height: px(
                props.framesUnavailable && props.frames.length === 0
                  ? FRAME_LANE_PX + WAVE_LANE_PX
                  : WAVE_LANE_PX,
              ),
            }}
          >
            <Show when={ready()}>
              <WaveformCanvas
                peaks={props.waveform.peaks}
                durationMs={durationMs()}
                status={props.waveform.status}
                startMs={view().startMs}
                endMs={viewEndMs()}
              />
            </Show>
            <WaveformStatus status={props.waveform.status} />
          </div>
          {/* Cut-away material stays visible but dimmed, so a bar can always
              be dragged back out to recover it. */}
          <Show when={ready()}>
            <div
              aria-hidden="true"
              class="absolute inset-y-0 left-0 bg-black/55"
              style={{ width: px(Math.max(0, startX() - HANDLE_WIDTH_PX)) }}
            />
            <div
              aria-hidden="true"
              class="absolute inset-y-0 right-0 bg-black/55"
              style={{
                width: px(Math.max(0, HANDLE_WIDTH_PX + trackWidth() - endX())),
              }}
            />
            {/* The kept range's frame, joining the two bars. */}
            <div
              aria-hidden="true"
              class="bg-accent absolute top-0 h-[3px]"
              style={{
                left: px(startX() - HANDLE_WIDTH_PX),
                width: px(endX() - startX()),
              }}
            />
            <div
              aria-hidden="true"
              class="bg-accent absolute bottom-0 h-[3px]"
              style={{
                left: px(startX() - HANDLE_WIDTH_PX),
                width: px(endX() - startX()),
              }}
            />
          </Show>
        </div>

        <Show when={ready()}>
          <div
            class="pointer-events-none absolute inset-y-0"
            style={{
              left: px(startX() - HANDLE_WIDTH_PX),
              width: px(endX() - startX() + HANDLE_WIDTH_PX * 2),
            }}
          >
            <TrimHandles
              variant="timeline"
              playback={props.playback}
              activeEdge={activeEdge()}
            />
          </div>
        </Show>

        <div
          ref={(element) => (playhead = element)}
          aria-hidden="true"
          class="pointer-events-none absolute -top-0.5 -bottom-0.5 left-0 z-20 w-0"
        >
          <div class="absolute inset-y-0 -left-[1.5px] w-[3px] rounded-full bg-white shadow-[0_0_0_1px_rgba(0,0,0,0.35),0_0_6px_rgba(0,0,0,0.5)]" />
        </div>
      </div>
    </div>
  )
}

type Tile = { index: number; url: string; left: number }

/**
 * Narrow frame crops laid along the visible time window. Tiles are anchored
 * to source time so they travel with a pan, and each shows the loaded frame
 * nearest its middle — a zoomed strip repeats frames rather than going blank.
 */
export function FilmstripTiles(props: {
  frames: FilmstripFrame[]
  viewStartMs: number
  viewEndMs: number
  pxPerMs: number
  tileWidth?: number
  height?: string
}) {
  const tileWidth = () => props.tileWidth ?? TILE_WIDTH_PX
  const tiles = createMemo(() => {
    const { frames, viewStartMs, viewEndMs, pxPerMs } = props
    let frame = frames[0]
    if (!frame || pxPerMs <= 0) return []
    // Both samples and tile centers advance in time, so each frame is
    // visited once. Prefer the earlier sample at an exact midpoint.
    let cursor = 1
    const tileMs = tileWidth() / pxPerMs
    const first = Math.floor(viewStartMs / tileMs)
    const last = Math.ceil(viewEndMs / tileMs)
    const result: Tile[] = []
    for (let index = first; index < last; index++) {
      const center = (index + 0.5) * tileMs
      let next = frames[cursor]
      while (
        next &&
        Math.abs(next.timeMs - center) < Math.abs(frame.timeMs - center)
      ) {
        frame = next
        next = frames[++cursor]
      }
      result.push({
        index,
        url: frame.url,
        left: (index * tileMs - viewStartMs) * pxPerMs,
      })
    }
    return result
  })
  return (
    <Show when={tiles().length > 0}>
      <div aria-hidden="true">
        <For each={tiles()} keyed={(tile) => tile.index}>
          {(tile) => (
            <img
              src={tile().url}
              alt=""
              draggable={false}
              class="absolute top-0 object-cover"
              style={{
                left: px(tile().left),
                width: px(tileWidth() + 0.5),
                height: props.height ?? px(FRAME_LANE_PX),
              }}
            />
          )}
        </For>
      </div>
    </Show>
  )
}
