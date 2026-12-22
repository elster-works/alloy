import type { JSX } from "@solidjs/web"
import { createSignal, Match, Show, Switch } from "solid-js"
import type { Accessor } from "solid-js"

import { t } from "@/i18n"
import { flushPlayerVolume, usePlayerVolume } from "@/lib/player-volume"
import { handleSliderKey } from "@/lib/slider-keyboard"
import { Button } from "@/ui/components/button"
import { Volume1Icon, Volume2Icon, VolumeXIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import type { VideoPlayerHandle } from "./video-player-types"

type RailHandler<E extends Event> = JSX.EventHandler<HTMLDivElement, E>

const VOLUME_STEP = 0.1
const VOLUME_PAGE_STEP = 0.2

/** Volume controls for a player whose chrome lives outside it. */
export function useExternalVideoVolume(
  player: Accessor<VideoPlayerHandle | null | undefined>,
) {
  const state = usePlayerVolume()
  return {
    state,
    toggleMute: () => player()?.setMuted(!state().muted),
    setVolume: (volume: number) => player()?.setVolume(volume),
    finishVolumeChange: flushPlayerVolume,
  }
}

export function VolumeControl(props: {
  muted: boolean
  volume: number
  onToggleMute: () => void
  onVolumeChange: (next: number) => void
  onVolumeChangeEnd?: () => void
  showSlider?: boolean
  /** Extra classes on the outer wrapper — useful when the control is placed in an external toolbar row. */
  class?: string
  /** Override the icon button styling (size, colors). */
  iconClassName?: string
  /** Override the Lucide icon glyph styling. */
  iconGlyphClassName?: string
}) {
  let rail: HTMLDivElement | undefined
  let draggingId: number | null = null
  const [dragging, setDragging] = createSignal(false)

  const effective = () => (props.muted ? 0 : props.volume)
  const level = () =>
    props.muted || props.volume === 0
      ? "muted"
      : props.volume < 0.5
        ? "low"
        : "high"
  const glyphClass = () =>
    cn(
      "size-[18px] stroke-[1.8] drop-shadow-[0_0_6px_color-mix(in_oklab,var(--accent)_75%,transparent)]",
      props.iconGlyphClassName,
    )

  const computeVolume = (clientY: number): number => {
    if (!rail) return 0
    const rect = rail.getBoundingClientRect()
    const insetPx = 20
    const trackHeight = Math.max(1, rect.height - insetPx * 2)
    return Math.min(
      1,
      Math.max(0, (rect.bottom - insetPx - clientY) / trackHeight),
    )
  }

  const onPointerDown: RailHandler<PointerEvent> = (e) => {
    e.preventDefault()
    e.stopPropagation()
    e.currentTarget.focus()
    e.currentTarget.setPointerCapture(e.pointerId)
    draggingId = e.pointerId
    setDragging(true)
    props.onVolumeChange(computeVolume(e.clientY))
  }
  const onPointerMove: RailHandler<PointerEvent> = (e) => {
    if (draggingId !== e.pointerId) return
    e.preventDefault()
    e.stopPropagation()
    props.onVolumeChange(computeVolume(e.clientY))
  }
  const onPointerUp: RailHandler<PointerEvent> = (e) => {
    if (draggingId !== e.pointerId) return
    e.preventDefault()
    e.stopPropagation()
    e.currentTarget.releasePointerCapture(e.pointerId)
    draggingId = null
    setDragging(false)
    props.onVolumeChangeEnd?.()
  }

  const onKeyDown: RailHandler<KeyboardEvent> = (e) => {
    handleSliderKey(
      e,
      {
        value: effective(),
        min: 0,
        max: 1,
        step: VOLUME_STEP,
        pageStep: VOLUME_PAGE_STEP,
      },
      (next) => props.onVolumeChange(next),
    )
  }

  return (
    <div
      class={cn(
        "group/vol relative flex items-center select-none before:absolute before:bottom-full before:left-1/2 before:h-3 before:w-8 before:-translate-x-1/2 before:content-['']",
        props.class,
      )}
    >
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={props.muted ? t("Unmute") : t("Mute")}
        onClick={() => props.onToggleMute()}
        class={cn(
          "size-[52px] shrink-0 rounded-full text-foreground hover:bg-transparent hover:text-foreground hover:shadow-none focus-visible:ring-ring",
          props.iconClassName,
        )}
      >
        <Switch fallback={<Volume2Icon class={glyphClass()} />}>
          <Match when={level() === "muted"}>
            <VolumeXIcon class={glyphClass()} />
          </Match>
          <Match when={level() === "low"}>
            <Volume1Icon class={glyphClass()} />
          </Match>
        </Switch>
      </Button>

      <Show when={props.showSlider ?? true}>
        <div
          ref={rail}
          data-dragging={dragging() ? "true" : undefined}
          role="slider"
          aria-label={t("Volume")}
          aria-orientation="vertical"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(effective() * 100)}
          tabindex={0}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
          onKeyDown={onKeyDown}
          onKeyUp={() => props.onVolumeChangeEnd?.()}
          class={cn(
            "absolute bottom-[calc(100%+0.45rem)] left-1/2 z-10 flex h-32 w-10 -translate-x-1/2 cursor-pointer touch-none items-center justify-center overflow-visible rounded-full py-5",
            "border border-white/15 bg-[oklch(12%_0.01_250)] opacity-0 shadow-[0_18px_54px_-18px_rgb(0_0_0_/_0.72)] transition-[opacity,transform] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            "pointer-events-none translate-y-0 group-hover/vol:pointer-events-auto group-hover/vol:-translate-y-1 group-hover/vol:opacity-100",
            "focus-within:pointer-events-auto focus-within:-translate-y-1 focus-within:opacity-100",
            "data-[dragging=true]:pointer-events-auto data-[dragging=true]:-translate-y-1 data-[dragging=true]:opacity-100",
            "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
          )}
        >
          <div
            aria-hidden="true"
            class="absolute inset-y-5 left-1/2 w-[3px] -translate-x-1/2 rounded-full bg-white/25"
          />
          <div
            aria-hidden="true"
            class="bg-signal absolute bottom-5 left-1/2 w-[3px] -translate-x-1/2 rounded-full shadow-[0_0_14px_color-mix(in_oklab,var(--signal)_70%,transparent)]"
            style={{ height: `calc(${effective()} * (100% - 40px))` }}
          />
          <div
            aria-hidden="true"
            // Same primitive as the progress scrubber's knob: a plain
            // 10px dot, centred on its position.
            class="bg-signal absolute left-1/2 size-[10px] -translate-x-1/2 translate-y-1/2 rounded-full"
            style={{
              bottom: `calc(20px + ${effective()} * (100% - 40px))`,
            }}
          />
        </div>
      </Show>
    </div>
  )
}
