import { createMemo, Show } from "solid-js"

import { t } from "@/i18n"
import { isFullscreenSupported } from "@/lib/fullscreen"
import { formatMediaDurationMs } from "@/lib/media-time"
import { Button } from "@/ui/components/button"
import { MaximizeIcon, PauseIcon, PlayIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import type { ScrubHandlers } from "./video-player-scrub"
import { usePlayerState } from "./video-player-store"
import type { QualityOption } from "./video-player-types"
import { VideoScrubber } from "./video-scrubber"
import { VideoSettingsMenu } from "./video-settings-menu"
import { VolumeControl } from "./video-volume-control"

const videoChromeIconClass =
  "size-10 rounded-full text-white shadow-none hover:bg-transparent hover:text-white hover:shadow-none focus-visible:ring-ring"
const videoChromeGlyphClass =
  "size-[18px] stroke-[2] [filter:drop-shadow(0_0_1px_rgba(0,0,0,0.4))_drop-shadow(0_1px_2px_rgba(0,0,0,0.3))]"
/** Touch chrome keeps a 44px target: big enough for a thumb, small enough that
 *  the controls don't crowd a phone-width player. */
const videoChromeCompactIconClass = "size-11"

type ChromeBarSize = "default" | "compact"

function chromeIconClass(size: ChromeBarSize): string {
  return cn(
    videoChromeIconClass,
    size === "compact" && videoChromeCompactIconClass,
  )
}

/** Playback state comes from the enclosing player's store. */
export function ChromeBar(props: {
  size?: ChromeBarSize
  container: HTMLDivElement | undefined
  /** The player container while it is the fullscreen element, else null. */
  fullscreenContainer: HTMLDivElement | null
  isCoarsePointer: boolean
  muted: boolean
  volume: number
  onTogglePlay: () => void
  onToggleMute: () => void
  onVolumeChange: (v: number) => void
  onVolumeChangeEnd: () => void
  onSeek: (sec: number) => void
  /** Timeline drags; without it a drag seeks on every move. */
  scrub?: ScrubHandlers
  onToggleFullscreen: () => void
  qualityOptions?: QualityOption[]
  selectedQualityId?: string
  onSelectQuality?: (qualityId: string) => void
  onPlaybackRateChange: (rate: number) => void
  /** Keeps the bar shown while the settings menu anchored to it is open. */
  onSettingsOpenChange: (open: boolean) => void
}) {
  const state = usePlayerState()
  const size = () => props.size ?? "default"
  const isFullscreen = () => props.fullscreenContainer !== null

  return (
    <>
      {/* With the bar hidden, a hairline timeline along the bottom edge
          keeps progress in view on every pointer. It fades in only once the
          bar has faded out, so the two timelines never show together. */}
      <Show when={!state.chromeVisible}>
        <div class="animate-in fade-in-0 fill-mode-backwards pointer-events-auto absolute inset-x-0 bottom-0 z-30 delay-[var(--duration-fast)] duration-[var(--duration-fast)]">
          <ChromeTimeline
            onSeek={props.onSeek}
            scrub={props.scrub}
            variant="edge"
          />
        </div>
      </Show>

      <div
        class={cn(
          "pointer-events-none absolute inset-x-0 bottom-0 isolate z-20 flex items-center gap-1 px-1 pt-2 pb-[env(safe-area-inset-bottom)] transition-[opacity,transform] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
          "bg-gradient-to-t from-black/95 via-black/70 to-transparent pt-20",
          state.chromeVisible
            ? "translate-y-0 opacity-100"
            : "translate-y-1 opacity-0",
          state.chromeVisible && "pointer-events-auto",
          isFullscreen() &&
            "pr-[max(2px,calc(env(safe-area-inset-right)+2px))] pl-[max(2px,calc(env(safe-area-inset-left)+2px))]",
        )}
      >
        <div
          class={cn(
            "flex min-h-[60px] min-w-0 flex-1 items-center gap-1",
            size() === "compact" && "min-h-[52px]",
          )}
        >
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={state.playing ? t("Pause") : t("Play")}
            onClick={() => props.onTogglePlay()}
            class={chromeIconClass(size())}
          >
            <Show
              when={state.playing}
              fallback={
                <PlayIcon fill="currentColor" class={videoChromeGlyphClass} />
              }
            >
              <PauseIcon fill="currentColor" class={videoChromeGlyphClass} />
            </Show>
          </Button>

          <VolumeControl
            muted={props.muted}
            volume={props.volume}
            onToggleMute={props.onToggleMute}
            onVolumeChange={props.onVolumeChange}
            onVolumeChangeEnd={props.onVolumeChangeEnd}
            showSlider={!props.isCoarsePointer}
            iconGlyphClassName={videoChromeGlyphClass}
            iconClassName={chromeIconClass(size())}
          />

          <Show when={size() !== "compact"}>
            <ChromeTimeReadout />
          </Show>

          <ChromeTimeline
            onSeek={props.onSeek}
            scrub={props.scrub}
            variant="translucent"
            expandHitArea={props.isCoarsePointer}
          />

          <VideoSettingsMenu
            sheet={props.isCoarsePointer}
            sheetContainer={props.fullscreenContainer}
            popoverContainer={props.container}
            triggerClassName={chromeIconClass(size())}
            glyphClassName={videoChromeGlyphClass}
            qualityOptions={props.qualityOptions}
            selectedQualityId={props.selectedQualityId}
            onSelectQuality={props.onSelectQuality}
            playbackRate={state.playbackRate}
            onPlaybackRateChange={props.onPlaybackRateChange}
            onOpenChange={props.onSettingsOpenChange}
          />

          <Show when={isFullscreenSupported()}>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={
                isFullscreen() ? t("Exit fullscreen") : t("Fullscreen")
              }
              onClick={() => props.onToggleFullscreen()}
              class={chromeIconClass(size())}
            >
              <MaximizeIcon class={videoChromeGlyphClass} />
            </Button>
          </Show>
        </div>
      </div>
    </>
  )
}

/** Elapsed and total time, e.g. "0:08 / 0:13". */
function ChromeTimeReadout() {
  const state = usePlayerState()
  // Whole-second memos so the formatted strings only update at 1 Hz.
  const elapsed = createMemo(() => Math.floor(state.currentTime))
  const total = createMemo(() => Math.floor(state.duration))
  return (
    <Show when={Number.isFinite(state.duration) && state.duration > 0}>
      <span class="shrink-0 px-1 text-[13px] font-semibold whitespace-nowrap text-white tabular-nums [text-shadow:0_1px_2px_rgb(0_0_0_/_0.5)]">
        {formatMediaDurationMs(elapsed() * 1000)}
        <span class="text-white/60"> / </span>
        {formatMediaDurationMs(total() * 1000)}
      </span>
    </Show>
  )
}

/** The scrubber, which follows the playback clock. */
function ChromeTimeline(props: {
  onSeek: (sec: number) => void
  scrub?: ScrubHandlers
  variant: "translucent" | "edge"
  expandHitArea?: boolean
}) {
  const state = usePlayerState()
  // Skip driving the hidden translucent scrubber while chrome is faded out, so
  // only one VideoScrubber updates per animation frame.
  const activeTime = () =>
    props.variant === "translucent" && !state.chromeVisible
      ? 0
      : state.currentTime
  const scrubber = () => (
    <VideoScrubber
      currentTime={activeTime()}
      duration={state.duration}
      bufferedStart={state.bufferedStart}
      bufferedEnd={state.bufferedEnd}
      onSeek={props.onSeek}
      scrub={props.scrub}
      variant={props.variant}
      expandHitArea={props.expandHitArea}
    />
  )
  return (
    <Show when={props.variant !== "edge"} fallback={scrubber()}>
      <div class="min-w-0 flex-1 px-2">{scrubber()}</div>
    </Show>
  )
}
