import type { JSX } from "@solidjs/web"
import { children, Show } from "solid-js"

import { isPageKeyPress } from "@/components/video/video-keyboard"
import { t } from "@/i18n"
import { formatTrimMs } from "@/lib/media-time"
import { Button } from "@/ui/components/button"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { PauseIcon, PlayIcon, RotateCcwIcon, SquareIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import type { TrimPlayback } from "./use-trim-playback"

/** Transport row above the trim bar: play/stop/reset plus the time readout. */
export function TrimTransportControls(props: {
  playback: TrimPlayback
  /** Extra editor actions rendered at the row's right edge. */
  trailing?: JSX.Element
}) {
  const trailing = children(() => props.trailing)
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
    <div class="flex items-center gap-2">
      <div class="flex items-center gap-1">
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
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t("Stop")}
          title={t("Stop")}
          onClick={() => props.playback.stopPlayback()}
        >
          <SquareIcon />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t("Reset trim")}
          title={t("Reset trim")}
          onClick={() => props.playback.resetTrim()}
          disabled={!props.playback.trimmed()}
          class={cn(
            "text-foreground-faint hover:text-foreground transition-opacity",
            !props.playback.trimmed() && "pointer-events-none opacity-0",
          )}
        >
          <RotateCcwIcon />
        </Button>
      </div>
      <span class="text-foreground-muted font-mono text-sm tabular-nums">
        <TrimElapsed playback={props.playback} /> /{" "}
        {formatTrimMs(props.playback.rangeMs())}
      </span>
      <Show when={props.playback.trimmed()}>
        <span class="text-foreground-faint font-mono text-sm tabular-nums">
          {t("Trimmed to")} {formatTrimMs(props.playback.trim().startMs)} {"–"}{" "}
          {formatTrimMs(props.playback.trim().endMs)}
        </span>
      </Show>
      <Show when={trailing.toArray().length > 0}>
        <div class="ml-auto flex items-center gap-1">{trailing()}</div>
      </Show>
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
