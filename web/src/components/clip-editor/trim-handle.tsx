import { Show } from "solid-js"

import { t } from "@/i18n"
import { formatTrimMs } from "@/lib/media-time"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import type { TrimPlayback, TrimTarget } from "./use-trim-playback"

/** All three sliders move by 100 ms, or one second with Shift. */
export function nudgeTrim(
  playback: TrimPlayback,
  target: TrimTarget,
  e: KeyboardEvent,
) {
  if (
    playback.durationMs() <= 0 ||
    (e.key !== "ArrowLeft" && e.key !== "ArrowRight")
  )
    return
  e.preventDefault()
  e.stopPropagation()
  const { startMs, endMs } = playback.trim()
  const at = target === "end" ? endMs : startMs
  const step = e.shiftKey ? 1000 : 100
  playback.adjustTrim(target, at + (e.key === "ArrowLeft" ? -step : step))
}

/** Slim edges in the desktop bar, chevrons framing the touch timeline. */
export function TrimHandles(props: {
  playback: TrimPlayback
  variant: "bar" | "timeline"
  activeEdge?: "start" | "end" | null
}) {
  const handle = (edge: "start" | "end") => {
    const start = edge === "start"
    const valueMs = () =>
      start ? props.playback.trim().startMs : props.playback.trim().endMs
    return (
      <div
        data-trim-handle={edge}
        role="slider"
        aria-label={start ? t("Trim start") : t("Trim end")}
        aria-valuemin={0}
        aria-valuemax={Math.round(props.playback.durationMs() / 1000)}
        aria-valuenow={Math.round(valueMs() / 1000)}
        aria-valuetext={formatTrimMs(valueMs())}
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
