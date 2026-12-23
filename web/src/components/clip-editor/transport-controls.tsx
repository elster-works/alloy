import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { isPageKeyPress } from "@/components/video/video-keyboard"
import { t } from "@/i18n"
import { formatTrimMs } from "@/lib/media-time"
import { Button } from "@/ui/components/button"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { PauseIcon, PlayIcon, RotateCcwIcon } from "@/ui/icons"

import type { TrimPlayback } from "./use-trim-playback"

/** Transport row above the trim bar: playback time and selection actions. */
export function TrimTransportControls(props: {
  playback: TrimPlayback
  /** Extra editor actions rendered at the row's right edge. */
  trailing?: JSX.Element
}) {
  const playLabel = () =>
    props.playback.playing() ? t("Pause (Space)") : t("Play (Space)")
  // The key the button names works from anywhere on the page, but never takes
  // Space from a control or a dialog that has focus.
  useEventListener(window, "keydown", (event) => {
    if (event.key !== " " || !isPageKeyPress(event)) return
    event.preventDefault()
    props.playback.togglePlayback()
  })
  return (
    <div class="flex flex-wrap items-center gap-2">
      <Button
        type="button"
        variant="secondary"
        size="icon-sm"
        aria-label={playLabel()}
        title={playLabel()}
        onClick={() => props.playback.togglePlayback()}
      >
        <Show when={props.playback.playing()} fallback={<PlayIcon />}>
          <PauseIcon />
        </Show>
      </Button>
      <span class="text-foreground-muted font-mono text-sm tabular-nums">
        <TrimElapsed playback={props.playback} /> /{" "}
        {formatTrimMs(props.playback.rangeMs())}
      </span>
      <div class="ml-auto flex flex-wrap items-center justify-end gap-1">
        <Show when={props.playback.trimmed()}>
          <span class="text-foreground-muted font-mono text-xs tabular-nums">
            {t("Trimmed to")} {formatTrimMs(props.playback.trim().startMs)}{" "}
            {"–"} {formatTrimMs(props.playback.trim().endMs)}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t("Reset trim")}
            title={t("Reset trim")}
            onClick={() => props.playback.resetTrim()}
          >
            <RotateCcwIcon />
          </Button>
        </Show>
        {props.trailing}
      </div>
    </div>
  )
}

/** The elapsed time within the kept range, following the playhead. */
export function TrimElapsed(props: { playback: TrimPlayback }) {
  return (
    <>
      {formatTrimMs(
        Math.min(
          props.playback.rangeMs(),
          Math.max(
            0,
            props.playback.currentMs() - props.playback.trim().startMs,
          ),
        ),
      )}
    </>
  )
}
