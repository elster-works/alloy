import { createSignal, Show } from "solid-js"

import {
  WaveformCanvas,
  WaveformStatus,
} from "@/components/media/waveform-canvas"
import { t } from "@/i18n"
import { formatTrimMs } from "@/lib/media-time"
import type { MediaWaveformState } from "@/lib/media-waveform"
import { cn } from "@/ui/lib/utils"

import { TrimHandles, nudgeTrim } from "./trim-handle"
import type { TrimPlayback, TrimTarget } from "./use-trim-playback"

const TRIM_DRAG_THRESHOLD_PX = 4

type TrackPointerEvent = PointerEvent & { currentTarget: HTMLDivElement }
type DragState = {
  pointerId: number
  target: TrimTarget | "seek"
  startX: number
  startY: number
  grabOffsetMs: number
  // A click on a handle or the selection seeks until it becomes a drag.
  tapMs: number | null
}

/**
 * Simple single-range trimmer for the publish screen: an audio waveform for
 * the whole capture with one kept range styled like a selected clip block.
 * Dragging the block slides the trim window; dragging either edge resizes it.
 * Material outside the range stays visible but dimmed. Clicking or dragging
 * the strip scrubs the playhead.
 */
export function TrimBar(props: {
  waveform: MediaWaveformState
  playback: TrimPlayback
}) {
  const durationMs = () => props.playback.durationMs()
  const startMs = () => props.playback.trim().startMs
  const endMs = () => props.playback.trim().endMs
  // Per-pointer drag bookkeeping stays out of reactive state; only whether
  // a drag is on (for the cursor) renders.
  let drag: DragState | null = null
  const [dragging, setDragging] = createSignal(false)
  const ready = () => durationMs() > 0

  const sourceMs = (e: TrackPointerEvent) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const pct = Math.min(1, Math.max(0, (e.clientX - rect.left) / rect.width))
    return pct * durationMs()
  }

  const onPointerDown = (e: TrackPointerEvent) => {
    if (!ready() || e.button !== 0 || !(e.target instanceof Element)) return
    const handle = e.target.closest<HTMLElement>("[data-trim-handle]")
    const target = handle
      ? handle.dataset.trimHandle === "start"
        ? "start"
        : "end"
      : e.target.closest("[data-trim-move]")
        ? "move"
        : "seek"
    const ms = sourceMs(e)
    e.currentTarget.setPointerCapture(e.pointerId)
    drag = {
      pointerId: e.pointerId,
      target,
      startX: e.clientX,
      startY: e.clientY,
      // Keep the grabbed point under the pointer when sliding a selection.
      grabOffsetMs: target === "move" ? ms - startMs() : 0,
      tapMs:
        target === "start"
          ? startMs()
          : target === "end"
            ? endMs()
            : target === "move"
              ? ms
              : null,
    }
    setDragging(true)
    if (target === "seek") props.playback.scrub(ms)
  }

  const onPointerMove = (e: TrackPointerEvent) => {
    if (!drag || drag.pointerId !== e.pointerId) return
    if (drag.tapMs !== null) {
      if (
        Math.hypot(e.clientX - drag.startX, e.clientY - drag.startY) <
        TRIM_DRAG_THRESHOLD_PX
      )
        return
      drag.tapMs = null
    }
    const ms = sourceMs(e)
    if (drag.target === "seek") props.playback.scrub(ms)
    else props.playback.adjustTrim(drag.target, ms - drag.grabOffsetMs)
  }

  const finishPointer = (e: TrackPointerEvent) => {
    if (!drag || drag.pointerId !== e.pointerId) return
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
    const { tapMs } = drag
    drag = null
    setDragging(false)
    if (e.type === "pointerup" && tapMs !== null) props.playback.scrub(tapMs)
  }

  const startPct = () => (ready() ? (startMs() / durationMs()) * 100 : 0)
  const endPct = () => (ready() ? (endMs() / durationMs()) * 100 : 100)

  return (
    <div
      class={cn(
        "relative h-20 touch-none select-none",
        ready() && (dragging() ? "cursor-grabbing" : "cursor-pointer"),
      )}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={finishPointer}
      onPointerCancel={finishPointer}
    >
      <div class="bg-surface-raised absolute inset-x-0 top-4 bottom-0 overflow-hidden rounded-md">
        <WaveformCanvas
          peaks={props.waveform.peaks}
          durationMs={durationMs()}
          status={props.waveform.status}
        />
        <WaveformStatus status={props.waveform.status} />
        {/* Cut-away material outside the kept range stays visible, dimmed
            toward the sunken surface so it reads as excluded on either theme,
            while the handles can always be dragged back out to recover it. */}
        <div
          aria-hidden="true"
          class="bg-surface-sunken/65 absolute inset-y-0 left-0"
          style={{ width: `${startPct()}%` }}
        />
        <div
          aria-hidden="true"
          class="bg-surface-sunken/65 absolute inset-y-0 right-0"
          style={{ width: `${Math.max(0, 100 - endPct())}%` }}
        />
      </div>

      {/* Kept range: a selected clip block over the full source strip. */}
      <div
        data-trim-move=""
        class={cn(
          "border-accent absolute inset-y-0 z-10 overflow-hidden rounded-md border-2",
          dragging() ? "cursor-grabbing" : "cursor-grab",
        )}
        style={{
          left: `${startPct()}%`,
          width: `${Math.max(0, endPct() - startPct())}%`,
        }}
      >
        <div
          role="slider"
          aria-label={t("Move trim window")}
          aria-valuemin={0}
          aria-valuemax={Math.round(
            Math.max(0, durationMs() - (endMs() - startMs())) / 1000,
          )}
          aria-valuenow={Math.round(startMs() / 1000)}
          aria-valuetext={`${formatTrimMs(startMs())} - ${formatTrimMs(endMs())}`}
          tabindex={0}
          onKeyDown={(e) => nudgeTrim(props.playback, "move", e)}
          class="bg-accent text-accent-foreground focus-visible:ring-ring flex h-4 items-center gap-1 px-4 text-[10px] leading-none font-semibold focus-visible:ring-2 focus-visible:outline-none"
        >
          <span class="truncate">{t("Trim selection")}</span>
          <span class="ml-auto shrink-0 tabular-nums opacity-80">
            {formatTrimMs(endMs() - startMs())}
          </span>
        </div>
        <TrimHandles variant="bar" playback={props.playback} />
      </div>

      <Show when={ready()}>
        <TrimPlayhead
          currentMs={props.playback.currentMs()}
          durationMs={durationMs()}
        />
      </Show>
    </div>
  )
}

/**
 * The playhead. Only its `left` follows the per-frame position, so playback
 * touches one style property instead of the strip.
 */
function TrimPlayhead(props: { currentMs: number; durationMs: number }) {
  return (
    <div
      aria-hidden="true"
      class="pointer-events-none absolute -inset-y-1 z-30"
      style={{
        left: `${Math.min(100, Math.max(0, (props.currentMs / props.durationMs) * 100))}%`,
      }}
    >
      <div class="bg-foreground absolute inset-y-0 w-0.5 -translate-x-1/2 rounded-full shadow-[0_0_4px_rgba(0,0,0,0.6)]" />
      <div class="bg-foreground absolute -top-1 size-2.5 -translate-x-1/2 rounded-full shadow-[0_0_4px_rgba(0,0,0,0.6)]" />
    </div>
  )
}
