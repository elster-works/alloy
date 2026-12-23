import { Show } from "solid-js"

import { t } from "@/i18n"
import { formatTrimMs } from "@/lib/media-time"
import { handleSliderKey } from "@/lib/slider-keyboard"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  MIN_TRIM_MS,
  type TrimPlayback,
  type TrimTarget,
} from "./use-trim-playback"

const TRIM_STEP_MS = 100
const TRIM_PAGE_STEP_MS = 1000

/** Where a trim slider is and how far it can go without crossing the other. */
function trimRangeOf(playback: TrimPlayback, target: TrimTarget) {
  const { startMs, endMs } = playback.trim()
  const durationMs = playback.durationMs()
  switch (target) {
    case "start":
      return { value: startMs, min: 0, max: endMs - MIN_TRIM_MS }
    case "end":
      return { value: endMs, min: startMs + MIN_TRIM_MS, max: durationMs }
    case "move":
      return { value: startMs, min: 0, max: durationMs - (endMs - startMs) }
  }
}

/** All three sliders move by 100 ms, or by one second with Shift or Page. */
export function nudgeTrim(
  playback: TrimPlayback,
  target: TrimTarget,
  e: KeyboardEvent,
) {
  if (playback.durationMs() <= 0) return
  handleSliderKey(
    e,
    {
      ...trimRangeOf(playback, target),
      step: TRIM_STEP_MS,
      pageStep: TRIM_PAGE_STEP_MS,
    },
    (next) => playback.adjustTrim(target, next),
  )
}

/** Slim edges in the desktop bar, chevrons framing the touch timeline. */
export function TrimHandles(props: {
  playback: TrimPlayback
  variant: "bar" | "timeline"
  activeEdge?: "start" | "end" | null
}) {
  const handle = (edge: "start" | "end") => {
    const start = edge === "start"
    const range = () => trimRangeOf(props.playback, edge)
    return (
      <div
        data-trim-handle={edge}
        role="slider"
        aria-label={start ? t("Trim start") : t("Trim end")}
        aria-valuemin={Math.round(range().min / 1000)}
        aria-valuemax={Math.round(Math.max(0, range().max) / 1000)}
        aria-valuenow={Math.round(range().value / 1000)}
        aria-valuetext={formatTrimMs(range().value)}
        tabindex="0"
        onKeyDown={(e) => nudgeTrim(props.playback, edge, e)}
        class={cn(
          "bg-accent absolute inset-y-0 flex cursor-ew-resize items-center justify-center",
          start ? "left-0" : "right-0",
          // Widen the hit area beyond the visible grip.
          "after:absolute after:inset-y-0",
          "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
          props.variant === "bar"
            ? cn(
                "z-20 w-2.5 after:-inset-x-1.5",
                start ? "rounded-l-md" : "rounded-r-md",
              )
            : cn(
                "pointer-events-auto z-10 w-4 text-accent-foreground transition-[filter]",
                start
                  ? "rounded-l-md after:-right-1 after:-left-4"
                  : "rounded-r-md after:-right-4 after:-left-1",
                props.activeEdge === edge && "brightness-125",
              ),
        )}
      >
        <Show
          when={props.variant === "bar"}
          fallback={
            start ? (
              <ChevronLeftIcon class="size-4 stroke-[3]" />
            ) : (
              <ChevronRightIcon class="size-4 stroke-[3]" />
            )
          }
        >
          <span class="bg-accent-foreground/80 h-5 w-0.5 rounded-full" />
        </Show>
      </div>
    )
  }
  return (
    <>
      {handle("start")}
      {handle("end")}
    </>
  )
}
