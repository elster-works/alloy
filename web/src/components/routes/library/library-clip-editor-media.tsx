import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, Show, type Accessor } from "solid-js"

import { apiUrl } from "@/api/client"
import {
  MediaStage,
  mediaAspectRatio,
} from "@/components/clip-editor/media-stage"
import { TrimTransportControls } from "@/components/clip-editor/transport-controls"
import { TrimBar } from "@/components/clip-editor/trim-bar"
import type { TrimPlayback } from "@/components/clip-editor/use-trim-playback"
import {
  encodeProgress,
  QueueProgressBar,
} from "@/components/upload/queue-progress"
import { useUploadQueue } from "@/components/upload/upload-flow-queue-items"
import {
  useExternalVideoVolume,
  VideoPlayer,
  VolumeControl,
} from "@/components/video/video-player"
import { t } from "@/i18n"
import { type ClipRow, setClipPoster } from "@/lib/clip-queries"
import { clipRenditionFileUrl, clipThumbnail } from "@/lib/clip-urls"
import { canPlaySource } from "@/lib/media-capability"
import { clipHasNoAudioTrack, useMediaWaveform } from "@/lib/media-waveform"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Card } from "@/ui/components/card"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { Spinner } from "@/ui/components/spinner"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { ImageIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  LibraryEntryButtons,
  type LibraryNavigation,
} from "./library-entry-navigation"

/** The editor stage's sources for a clip; every field is an accessor. */
export function useClipEditorMedia(
  row: Accessor<ClipRow>,
  processing: Accessor<boolean>,
) {
  // Version the stream URL by the published source bytes only — deriving it
  // from thumb/status fields would reload the <video> mid-playback whenever a
  // background detail refetch lands.
  const mediaVersion = () => row().sourceVersion ?? ""
  const previewSrc = createMemo(() => {
    const clip = row()
    const sourcePlayable = canPlaySource(
      clip.sourceContentType ?? "video/mp4",
      clip.sourceCodecs ?? "",
    )
    if (sourcePlayable)
      return apiUrl("getClipOriginal", { path: { clipId: clip.id } })
    // For untrimmed clips, rendition time maps 1:1 to source time, so trim
    // math stays anchored to the original source even when previewing a
    // rendition.
    const playableRendition =
      clip.trimStartMs !== null
        ? undefined
        : clip.renditions.find((rendition) =>
            canPlaySource("video/mp4", rendition.codecs),
          )
    return playableRendition
      ? clipRenditionFileUrl(
          clip.id,
          playableRendition.name,
          playableRendition.version,
        )
      : null
  })
  // The preview timeline spans the uncut source.
  const durationHintMs = () => row().sourceDurationMs ?? row().durationMs
  const waveformSrc = () => {
    const version = row().waveformVersion
    return processing() || !version
      ? null
      : apiUrl("getClipWaveform", {
          path: { clipId: row().id },
          query: { v: version },
        })
  }
  const waveform = useMediaWaveform(
    () => (row().mediaKind === "image" ? null : waveformSrc()),
    () => {
      const src = waveformSrc()
      return src ? `clip:${row().id}:${src}` : null
    },
    () => durationHintMs() ?? 0,
    () => !processing() && clipHasNoAudioTrack(row()),
  )
  const serverPoster = () => clipThumbnail(row())
  // While the server still owes us a thumbnail, the upload queue may hold a
  // local poster for the pending card.
  const uploadQueue = useUploadQueue()
  const queuePoster = () => {
    if (!processing()) return undefined
    const entry = uploadQueue().find((item) => item.id === row().id)
    return entry?.thumbUrl ?? undefined
  }
  const playbackSrc = () => (processing() ? null : previewSrc())

  return {
    aspectRatio: () => mediaAspectRatio(row().width, row().height),
    waveform,
    mediaVersion,
    durationHint: () => {
      const ms = durationHintMs()
      return ms !== null && ms > 0 ? ms / 1000 : undefined
    },
    playbackSrc,
    poster: () => serverPoster() ?? queuePoster(),
    posterBlurHash: () => row().thumbBlurHash,
    previewUnavailable: () =>
      !processing() &&
      Boolean(row().sourceContentType || row().renditions.length > 0) &&
      playbackSrc() === null,
    fallbackSeed: () => row().gameId ?? row().id,
  }
}

export type ClipEditorMediaState = ReturnType<typeof useClipEditorMedia>
type EditorPlayerVolume = ReturnType<typeof useExternalVideoVolume>

/** The trim editor's volume control, bound to the preview player's volume. */
export function EditorVolumeControl(props: {
  playerVolume: EditorPlayerVolume
  iconClassName?: string
}) {
  return (
    <VolumeControl
      muted={props.playerVolume.state().muted}
      volume={props.playerVolume.state().volume}
      onToggleMute={props.playerVolume.toggleMute}
      onVolumeChange={props.playerVolume.setVolume}
      onVolumeChangeEnd={props.playerVolume.finishVolumeChange}
      iconClassName={props.iconClassName ?? "size-8 rounded-md"}
      iconGlyphClassName="size-4"
    />
  )
}

/**
 * The preview player on the editor stage. The desktop and touch layouts share
 * its source and playback wiring and differ only in chrome and time updates.
 */
export function ClipEditorVideo(props: {
  row: ClipRow
  media: ClipEditorMediaState
  playback: TrimPlayback
  /** Runs once the player paints its first frame. */
  onFrameReady?: () => void
  controls: boolean
  chromeSize?: "default" | "compact"
  onTimeUpdate?: (seconds: number) => void
}) {
  return (
    <Show when={props.media.playbackSrc()}>
      {(src) => (
        <VideoPlayer
          src={src()}
          durationHint={props.media.durationHint()}
          sourceIdentity={`${props.row.id}:${props.media.mediaVersion()}:${src()}`}
          poster={props.media.poster()}
          posterBlurHash={props.media.posterBlurHash()}
          fallbackSeed={props.media.fallbackSeed()}
          aspectRatio={props.media.aspectRatio()}
          maxDisplayHeight="100%"
          initialTime={props.playback.getCurrentMs() / 1000}
          playerRef={props.playback.playerRef}
          onPlayingChange={props.playback.setPlaying}
          onFrameReady={props.onFrameReady}
          onEnded={props.playback.handleEnded}
          controls={props.controls}
          enableHorizontalSeekShortcuts={props.controls}
          chromeSize={props.chromeSize}
          onVideoClick={
            props.controls ? undefined : () => props.playback.togglePlayback()
          }
          onTimeUpdate={props.onTimeUpdate}
        />
      )}
    </Show>
  )
}

export function ClipEditorStage(props: {
  row: ClipRow
  media: ClipEditorMediaState
  playback: TrimPlayback
  processing: boolean
  canManage: boolean
  navigation: LibraryNavigation
}) {
  const playerVolume = useExternalVideoVolume(props.playback.player)
  return (
    <section class="relative flex min-w-0 flex-col gap-3 lg:min-h-0">
      <MediaStage class="lg:bg-black" aspectRatio={props.media.aspectRatio()}>
        <Show
          when={props.media.playbackSrc()}
          fallback={<ClipEditorPreviewPlaceholder media={props.media} />}
        >
          <ClipEditorVideo
            row={props.row}
            media={props.media}
            playback={props.playback}
            controls={props.processing}
            onTimeUpdate={() => props.playback.handleTimeUpdate()}
          />
        </Show>
        <LibraryEntryButtons navigation={props.navigation} />
      </MediaStage>

      <Show
        when={props.processing}
        fallback={
          <ClipEditorTrimControls
            clipId={props.row.id}
            media={props.media}
            playback={props.playback}
            canManage={props.canManage}
            playerVolume={
              props.media.playbackSrc() && !props.media.previewUnavailable()
                ? playerVolume
                : undefined
            }
          />
        }
      >
        <ClipProcessingNotice row={props.row} />
      </Show>
    </section>
  )
}

export function ClipEditorPreviewPlaceholder(props: {
  media: ClipEditorMediaState
}) {
  const poster = useImageLoaded(() => props.media.poster())
  return (
    <div class="relative size-full overflow-hidden rounded-md">
      {/* Fade the gradient out under the painted poster so its letterbox
          bars show the page background, matching video playback. */}
      <MediaPlaceholder
        seed={props.media.fallbackSeed()}
        blurHash={props.media.posterBlurHash()}
        aspectRatio={props.media.aspectRatio()}
        class={cn(
          "transition-opacity duration-200 ease-out",
          poster.loaded() ? "opacity-0" : "opacity-100",
        )}
      />
      <Show when={props.media.poster()}>
        {(src) => (
          <img
            ref={poster.ref}
            src={src()}
            alt=""
            class="absolute inset-0 size-full object-contain"
            decoding="async"
            onLoad={poster.markLoaded}
          />
        )}
      </Show>
      <Show when={props.media.previewUnavailable()}>
        <div aria-hidden="true" class="absolute inset-0 bg-black/40" />
        <span class="relative z-10 flex size-full items-center justify-center px-4 text-center text-sm text-white/80">
          {t(
            "Preview unavailable in this browser — scrubbing and trimming still work.",
          )}
        </span>
      </Show>
    </div>
  )
}

function ClipEditorTrimControls(props: {
  clipId: string
  media: ClipEditorMediaState
  playback: TrimPlayback
  canManage: boolean
  playerVolume?: EditorPlayerVolume
}) {
  const trailing = (): JSX.Element => (
    <>
      <Show when={props.canManage}>
        <SetPosterButton clipId={props.clipId} playback={props.playback} />
      </Show>
      <Show when={props.playerVolume}>
        {(volume) => <EditorVolumeControl playerVolume={volume()} />}
      </Show>
    </>
  )
  return (
    <>
      <TrimTransportControls playback={props.playback} trailing={trailing()} />
      <TrimBar
        src={props.media.playbackSrc()}
        sourceKey={`clip:${props.clipId}:${props.media.mediaVersion()}:${props.media.playbackSrc()}`}
        waveform={props.media.waveform()}
        playback={props.playback}
      />
    </>
  )
}

// A seek lands on a frame near the requested time, not on it.
const SAME_FRAME_MS = 100

/**
 * Publishes the paused frame as the clip's poster — the server extracts it
 * from the stored source at the playhead's source-time position.
 */
export function SetPosterButton(props: {
  clipId: string
  playback: TrimPlayback
  /** Icon-only, for transport rows too narrow to carry the label. */
  compact?: boolean
}) {
  const feedback = useActionFeedback()
  const [requestedMs, setRequestedMs] = createSignal<number | null>(null)
  // "Try again" is for the frame that failed. Away from it, the button is
  // about the frame on screen again.
  const failedMs = createMemo(() => {
    const timeMs = requestedMs()
    return feedback.feedback().state === "error" &&
      timeMs !== null &&
      Math.abs(props.playback.currentMs() - timeMs) <= SAME_FRAME_MS
      ? timeMs
      : null
  })
  const state = () => {
    const current = feedback.feedback().state
    return current === "error" && failedMs() === null ? "idle" : current
  }
  const compact = () => props.compact ?? false
  // Compact mode lets the state icon stand in for the label on screen.
  const label = (text: string): JSX.Element =>
    compact() ? <span class="sr-only">{text}</span> : text
  return (
    <FeedbackButton
      type="button"
      variant="ghost"
      size={compact() ? "icon" : "sm"}
      disabled={state() === "pending"}
      state={state()}
      pendingLabel={label(t("Updating…"))}
      successLabel={label(t("Poster updated"))}
      errorLabel={label(t("Try again"))}
      aria-label={compact() ? t("Use frame as poster") : undefined}
      title={
        (state() === "error" ? feedback.feedback().message : null) ??
        (compact() ? t("Use frame as poster") : undefined)
      }
      onClick={() => {
        props.playback.player()?.pause()
        const clipId = props.clipId
        const timeMs = failedMs() ?? Math.round(props.playback.getCurrentMs())
        setRequestedMs(timeMs)
        void feedback.run(async () => {
          await setClipPoster(clipId, timeMs)
        }, t("Couldn't update the poster"))
      }}
    >
      <ImageIcon />
      {compact() ? null : t("Use frame as poster")}
    </FeedbackButton>
  )
}

/**
 * Encode progress under the stage, presented with the same stage label and
 * bar the library cards and the watch overlay use, so the running job reads
 * identically on every clip surface.
 */
export function ClipProcessingNotice(props: { row: ClipRow }) {
  const stage = createMemo(() => encodeProgress(props.row))
  return (
    <Card class="flex-row items-center gap-3 p-3">
      <Spinner class="size-4 shrink-0" />
      <div class="min-w-0 flex-1">
        <p class="text-foreground text-sm font-medium">{stage().label}</p>
        <QueueProgressBar
          value={stage().progress}
          indeterminate={stage().progress <= 0}
          showPercent
          label={stage().label}
          class="mt-1.5"
        />
      </div>
    </Card>
  )
}
