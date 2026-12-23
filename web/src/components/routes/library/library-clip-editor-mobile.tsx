import { createSignal, Show } from "solid-js"

import { MediaStage } from "@/components/clip-editor/media-stage"
import { TrimElapsed } from "@/components/clip-editor/transport-controls"
import { TrimTimeline } from "@/components/clip-editor/trim-timeline"
import type {
  TrimRange,
  TrimPlayback,
} from "@/components/clip-editor/use-trim-playback"
import { useExternalVideoVolume } from "@/components/video/video-player"
import { useInertOutside } from "@/hooks/use-inert-outside"
import { t } from "@/i18n"
import type { ClipRow } from "@/lib/clip-queries"
import { useMediaFilmstrip } from "@/lib/media-filmstrip"
import { formatTrimMs } from "@/lib/media-time"
import { Button } from "@/ui/components/button"
import { Card } from "@/ui/components/card"
import { FeedbackButton } from "@/ui/components/feedback-button"
import {
  PauseIcon,
  PlayIcon,
  RotateCcwIcon,
  SaveIcon,
  ScissorsIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  ClipEditorDetails,
  type ClipDetailsProps,
} from "./library-clip-editor-details"
import {
  ClipEditorPreviewPlaceholder,
  type ClipEditorMediaState,
  ClipEditorVideo,
  ClipProcessingNotice,
  EditorVolumeControl,
  SetPosterButton,
} from "./library-clip-editor-media"
import { LibraryEntryButtons } from "./library-entry-navigation"

interface MobileClipEditorProps {
  media: ClipEditorMediaState
  playback: TrimPlayback
  processing: boolean
  /** True when the viewer owns a ready clip, so the trim view is reachable. */
  canTrim: boolean
  /** Persisted trim bounds; the trim view reverts to these on cancel. */
  initialTrim: TrimRange | undefined
  details: ClipDetailsProps
}

/** Caps the stage on the details view, so the sheet below stays in reach. */
const STAGE_MAX_HEIGHT = "56dvh"

/**
 * Touch layout for the uploaded clip editor: one player stage with a
 * swappable body below it. The body is either the details sheet or the
 * trimmer — the desktop stage's transport row and trim bar are too wide to
 * sit beside a details sheet in a phone-width column.
 *
 * Trimming takes over the screen, like a phone's photo editor: the app's
 * header and navigation go away (they would drop the unsaved cut with one
 * tap), the player grows into the free space, and the trimmer and its commit
 * row sit at the bottom under the thumb. The stage stays mounted across both
 * views, so the player keeps its frame and position.
 */
export function MobileClipEditor(props: MobileClipEditorProps) {
  // The playback the trim view was opened for. New media brings its own, so
  // the view closes instead of returning on footage it wasn't opened for.
  const [trimming, setTrimming] = createSignal<TrimPlayback | null>(null)
  const trimView = () => trimming() === props.playback && props.canTrim
  let section: HTMLElement | undefined
  // Covering the header and navigation must also take them out of reach for
  // keyboards and screen readers, or they still drop the unsaved cut.
  useInertOutside(() => section, trimView)

  return (
    <section
      ref={(element) => (section = element)}
      aria-label={trimView() ? t("Trim clip") : undefined}
      class={cn(
        "flex w-full flex-col",
        trimView()
          ? // Panning anywhere would scroll the page underneath; every
            // control in the trimmer handles its own pointer input.
            "bg-background fixed inset-0 z-50 touch-none gap-3 pt-[max(0.75rem,env(safe-area-inset-top))] pr-[env(safe-area-inset-right)] pb-[max(0.75rem,env(safe-area-inset-bottom))] pl-[env(safe-area-inset-left)]"
          : "gap-4",
      )}
    >
      <div
        class={cn(
          trimView() &&
            "flex min-h-0 flex-1 items-center justify-center px-3 [container-type:size]",
        )}
      >
        <MediaStage
          aspectRatio={props.media.aspectRatio()}
          maxHeight={trimView() ? "100cqh" : STAGE_MAX_HEIGHT}
        >
          <Show
            when={props.media.playbackSrc()}
            fallback={<ClipEditorPreviewPlaceholder media={props.media} />}
          >
            <Show when={props.playback} keyed>
              {(playback) => (
                <MobileClipVideo
                  row={props.details.row}
                  media={props.media}
                  playback={playback}
                  trimming={trimView()}
                />
              )}
            </Show>
          </Show>
          {/* Navigating to the next entry would drop unsaved handles. */}
          <Show when={!trimView()}>
            <LibraryEntryButtons navigation={props.details.navigation} />
          </Show>
        </MediaStage>
      </div>

      <Show
        when={trimView()}
        fallback={
          <>
            <Show when={props.processing}>
              <ClipProcessingNotice row={props.details.row} />
            </Show>
            <Show when={!props.processing && props.canTrim}>
              <Button
                type="button"
                variant="secondary"
                size="lg"
                class="w-full"
                onClick={() => {
                  props.playback.player()?.pause()
                  setTrimming(props.playback)
                }}
              >
                <ScissorsIcon />
                {t("Trim clip")}
              </Button>
            </Show>

            <Card role="complementary" class="min-w-0">
              <ClipEditorDetails {...props.details} />
            </Card>
          </>
        }
      >
        <MobileTrimControls
          row={props.details.row}
          media={props.media}
          playback={props.playback}
          canManage={props.details.canManage}
          canSaveTrim={props.details.canSaveMedia}
          trimPending={props.details.mediaPending}
          trimError={props.details.mediaError}
          onSaveTrim={() => {
            // Stay in the trim view while the save is pending (the button
            // shows "Saving…") and on failure, so the unsaved handles remain
            // editable; the error shows above the commit row.
            void props.details.onSaveMedia().then((saved) => {
              if (saved) setTrimming(null)
            })
          }}
          onCancel={() => {
            props.playback.player()?.pause()
            const restored = props.initialTrim ?? {
              startMs: 0,
              endMs: props.playback.durationMs(),
            }
            props.playback.setTrim(restored)
            props.playback.setCurrentMs(restored.startMs)
            setTrimming(null)
          }}
        />
      </Show>
    </section>
  )
}

/**
 * The trimmer under the full-screen stage: the kept range's times, the
 * filmstrip trimmer, a transport row, and the commit row.
 */
function MobileTrimControls(props: {
  row: ClipRow
  media: ClipEditorMediaState
  playback: TrimPlayback
  canManage: boolean
  canSaveTrim: boolean
  trimPending: boolean
  trimError: string | null
  onSaveTrim: () => void
  onCancel: () => void
}) {
  const playerVolume = useExternalVideoVolume(props.playback.player)
  const filmstrip = useMediaFilmstrip(
    () => (props.media.previewUnavailable() ? null : props.media.playbackSrc()),
    () =>
      `clip:${props.row.id}:${props.media.mediaVersion()}:${props.media.playbackSrc()}`,
    () => props.playback.durationMs(),
  )
  return (
    <div class="flex w-full flex-col gap-3 px-4">
      <TrimTimeline
        waveform={props.media.waveform()}
        frames={filmstrip().frames}
        // No source to decode (idle) or no decoder (error): no frames are
        // coming, so the waveform takes the whole strip.
        framesUnavailable={
          filmstrip().status === "error" || filmstrip().status === "idle"
        }
        playback={props.playback}
      />

      <div class="flex items-center gap-1">
        <Button
          type="button"
          variant="secondary"
          size="icon"
          class="rounded-full"
          aria-label={props.playback.playing() ? t("Pause") : t("Play")}
          onClick={() => props.playback.togglePlayback()}
        >
          <Show when={props.playback.playing()} fallback={<PlayIcon />}>
            <PauseIcon />
          </Show>
        </Button>
        <span class="text-foreground-muted ml-2 font-mono text-sm tabular-nums">
          <TrimElapsed playback={props.playback} /> /{" "}
          {formatTrimMs(props.playback.rangeMs())}
        </span>
        <div class="ml-auto flex items-center">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("Reset trim")}
            disabled={!props.playback.trimmed()}
            onClick={() => props.playback.resetTrim()}
            class={cn(
              "text-foreground-faint transition-opacity",
              !props.playback.trimmed() && "pointer-events-none opacity-0",
            )}
          >
            <RotateCcwIcon />
          </Button>
          <Show when={props.canManage}>
            <SetPosterButton
              clipId={props.row.id}
              playback={props.playback}
              compact
            />
          </Show>
          <Show
            when={
              props.media.playbackSrc() && !props.media.previewUnavailable()
            }
          >
            <EditorVolumeControl
              playerVolume={playerVolume}
              iconClassName="size-9 rounded-md"
            />
          </Show>
        </div>
      </div>

      <p class="text-foreground-faint -mt-1 text-center text-xs">
        {t("Drag to scrub, pinch to zoom")}
      </p>

      <Show when={props.trimError}>
        {(error) => (
          <p role="alert" class="text-destructive text-center text-sm">
            {error()}
          </p>
        )}
      </Show>

      <div class="flex items-center justify-between gap-2">
        <Button
          type="button"
          variant="ghost"
          size="lg"
          disabled={props.trimPending}
          onClick={() => props.onCancel()}
        >
          {t("Cancel")}
        </Button>
        <FeedbackButton
          type="button"
          variant="primary"
          size="lg"
          disabled={!props.canSaveTrim}
          state={
            props.trimPending ? "pending" : props.trimError ? "error" : "idle"
          }
          pendingLabel={t("Saving…")}
          errorLabel={t("Try again")}
          onClick={() => props.onSaveTrim()}
        >
          <SaveIcon />
          {t("Save trim")}
        </FeedbackButton>
      </div>
    </div>
  )
}

/**
 * The stage player. Trimming drops the chrome bar so nothing covers the frame
 * the cut is being judged on; the controls below the stage drive playback
 * instead.
 */
function MobileClipVideo(props: {
  row: ClipRow
  media: ClipEditorMediaState
  playback: TrimPlayback
  trimming: boolean
}) {
  return (
    <ClipEditorVideo
      row={props.row}
      media={props.media}
      playback={props.playback}
      controls={!props.trimming}
      chromeSize={props.trimming ? undefined : "compact"}
      onTimeUpdate={(seconds) => {
        props.playback.handleTimeUpdate()
        if (!props.trimming) props.playback.setCurrentMs(seconds * 1000)
      }}
      onFrameReady={() => props.playback.seek(props.playback.getCurrentMs())}
    />
  )
}
