import type { JSX } from "@solidjs/web"
import { createMemo, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import { formatMediaDurationMs } from "@/lib/media-time"
import { cn } from "@/ui/lib/utils"

import type { ScrubHandlers } from "./video-player-scrub"

type RailHandler<E extends Event> = JSX.EventHandler<HTMLDivElement, E>

export function VideoScrubber(props: {
  currentTime: number
  duration: number
  /** Start of the buffered range shown; 0 when omitted. */
  bufferedStart?: number
  bufferedEnd: number
  /** Exact seeks: keyboard steps, and pointer drags without `scrub`. */
  onSeek: (sec: number) => void
  /**
   * Pointer drags, clicks included: the drag decides how often it seeks,
   * and the release lands exactly.
   */
  scrub?: ScrubHandlers
  /** Grows the invisible hit box only: the bar layers are absolutely centred,
   *  so a 4px track is still easy to grab with a thumb. */
  expandHitArea?: boolean
  /** "translucent" uses white-on-transparent track colours suitable for
   *  rails that sit on a plain dark background without a chrome surface. */
  variant?: "default" | "translucent" | "edge"
}) {
  let rail: HTMLDivElement | undefined
  let draggingId: number | null = null
  let dragSec = 0

  const variant = () => props.variant ?? "default"
  const ratio = (seconds: number) =>
    props.duration > 0 ? Math.min(1, Math.max(0, seconds / props.duration)) : 0
  const bufferedStartRatio = () => ratio(props.bufferedStart ?? 0)
  const bufferedRatio = () =>
    Math.max(0, ratio(props.bufferedEnd) - bufferedStartRatio())
  const progressRatio = () => ratio(props.currentTime)
  // Quantise ARIA announcements to whole seconds so t() and attribute writes
  // run at 1 Hz instead of every animation frame (60-144 Hz).
  const currentSec = createMemo(() => Math.round(props.currentTime))
  const durationSec = createMemo(() => Math.max(0, Math.round(props.duration)))
  const valueText = createMemo(() =>
    t("{current} of {duration}", {
      current: formatMediaDurationMs(currentSec() * 1000),
      duration: formatMediaDurationMs(durationSec() * 1000),
    }),
  )

  // Shared geometry for the three stacked bar layers (track → buffer →
  // progress). The edge variant hugs the bottom as a thin 2px rail.
  const barLayerClass = () =>
    variant() === "edge"
      ? "bottom-0 h-[2px]"
      : "top-1/2 h-[4px] -translate-y-1/2"

  const secFromClientX = (clientX: number): number => {
    if (!rail || props.duration <= 0) return 0
    const rect = rail.getBoundingClientRect()
    const pct = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
    return pct * props.duration
  }

  const onPointerDown: RailHandler<PointerEvent> = (e) => {
    if (props.duration <= 0) return
    e.currentTarget.setPointerCapture(e.pointerId)
    draggingId = e.pointerId
    dragSec = secFromClientX(e.clientX)
    if (props.scrub) props.scrub.start(dragSec)
    else props.onSeek(dragSec)
  }
  const onPointerMove: RailHandler<PointerEvent> = (e) => {
    if (draggingId !== e.pointerId) return
    dragSec = secFromClientX(e.clientX)
    if (props.scrub) props.scrub.move(dragSec)
    else props.onSeek(dragSec)
  }
  const onPointerUp: RailHandler<PointerEvent> = (e) => {
    if (draggingId !== e.pointerId) return
    if (e.currentTarget.hasPointerCapture(e.pointerId))
      e.currentTarget.releasePointerCapture(e.pointerId)
    draggingId = null
    // Only a release has a position. A cancelled pointer, or one whose
    // capture was taken away, ends where it last was.
    if (e.type === "pointerup") dragSec = secFromClientX(e.clientX)
    props.scrub?.end(dragSec)
  }
  // A rail that leaves the page mid-drag (the player swaps its timelines
  // when the controls show) gets no further pointer events. End the drag
  // here, or the player would stay paused with its clock held.
  onSettled(() => () => {
    if (draggingId === null) return
    draggingId = null
    props.scrub?.end(dragSec)
  })

  const onKeyDown: RailHandler<KeyboardEvent> = (e) => {
    if (e.key === "ArrowLeft") {
      e.preventDefault()
      props.onSeek(Math.max(0, props.currentTime - 5))
    } else if (e.key === "ArrowRight") {
      e.preventDefault()
      props.onSeek(Math.min(props.duration, props.currentTime + 5))
    } else if (e.key === "Home") {
      e.preventDefault()
      props.onSeek(0)
    } else if (e.key === "End") {
      e.preventDefault()
      props.onSeek(props.duration)
    }
  }

  return (
    <div
      ref={rail}
      role="slider"
      aria-label={t("Seek")}
      aria-valuemin={0}
      aria-valuemax={durationSec()}
      aria-valuenow={currentSec()}
      aria-valuetext={valueText()}
      tabindex={0}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onLostPointerCapture={onPointerUp}
      onKeyDown={onKeyDown}
      class={cn(
        "group/scrub relative w-full cursor-pointer touch-none",
        variant() === "edge" ? "h-3 rounded-none" : "h-3 rounded-full",
        props.expandHitArea && variant() !== "edge" && "h-8",
        "bg-transparent",
        variant() !== "edge" &&
          "transition-[height] duration-[var(--duration-fast)] ease-[var(--ease-out)] focus-visible:h-2",
        "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
      )}
    >
      {/* Layer 1 — full track (the whole bar). */}
      <div
        aria-hidden="true"
        class={cn(
          "absolute left-0 w-full rounded-full",
          barLayerClass(),
          variant() === "edge" ? "bg-white/15" : "bg-white/20",
        )}
      />
      {/* Layer 2 — buffered range. Kept dim so the played bar clearly reads
          as the brightest of the three layers. Uses scaleX for compositor-only updates. */}
      <div
        aria-hidden="true"
        class={cn(
          "absolute left-0 w-full origin-left rounded-full",
          barLayerClass(),
          variant() === "edge" ? "bg-white/25" : "bg-white/30",
        )}
        style={{
          transform: `translateX(${bufferedStartRatio() * 100}%) scaleX(${bufferedRatio()})`,
        }}
      />
      {/* Layer 3 — played progress. An accent glow lifts it off the buffered
          range even when the underlying frame is bright. */}
      <div
        aria-hidden="true"
        class={cn(
          "absolute left-0 w-full origin-left rounded-full bg-accent",
          barLayerClass(),
          variant() !== "edge" && "shadow-[0_0_8px_var(--accent-glow)]",
        )}
        style={{ transform: `scaleX(${progressRatio()})` }}
      />
      <Show when={variant() !== "edge"}>
        <div
          aria-hidden="true"
          class="pointer-events-none absolute inset-0"
          style={{ transform: `translate3d(${progressRatio() * 100}%, 0, 0)` }}
        >
          <div
            class={cn(
              "absolute top-1/2 left-0 size-[10px] -translate-x-1/2 -translate-y-1/2 rounded-full",
              "bg-accent",
              variant() === "translucent"
                ? "opacity-100"
                : "opacity-0 transition-opacity duration-[var(--duration-fast)] ease-[var(--ease-out)] group-hover/scrub:opacity-100 group-focus-visible/scrub:opacity-100",
            )}
          />
        </div>
      </Show>
    </div>
  )
}
