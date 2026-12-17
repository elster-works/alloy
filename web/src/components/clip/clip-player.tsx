import {
  createEffect,
  createMemo,
  createSignal,
  Errored,
  lazy,
  Loading,
  merge,
  Show,
} from "solid-js"

import type { Clip, ClipRendition } from "@/api/schema.gen"
import { mediaAspectRatio } from "@/components/clip-editor/media-stage"
import { ImageZoomButtons, useImageZoom } from "@/components/media/image-zoom"
import {
  resolvePlayback,
  type RenditionPlayback,
  type RenditionSource,
} from "@/components/video/video-media-engine"
import { VideoPlayer } from "@/components/video/video-player"
import { t } from "@/i18n"
import {
  CLIP_GRID_THUMBNAIL_SIZES,
  clipSourceFileUrl,
  clipRenditionFileUrl,
  clipThumbnail,
  clipThumbnailSrcSet,
} from "@/lib/clip-urls"
import { recordClipViewBestEffort } from "@/lib/clip-view-tracking"
import { compareRenditions } from "@/lib/contracts"
import { Button } from "@/ui/components/button"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { useMediaQuery } from "@/ui/hooks/use-media-query"
import { RefreshCwIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

import type { useClipRetry } from "./use-clip-retry"

// Only a screenshot shows it, so a video never loads the slider.
const ImageZoomSlider = lazy(
  () => import("@/components/media/image-zoom-controls"),
  { export: "ImageZoomSlider" },
)
const ClipEncodeStatus = lazy(() => import("./clip-encode-status"), {
  export: "ClipEncodeStatus",
})

/** What a clip that is still encoding shows until its stage has loaded. */
function ProcessingLabel() {
  return (
    <span class="text-sm font-medium text-white/90">{t("Processing")}</span>
  )
}

// Rendition names are resolution tiers ("1080p60"), so "source" never collides.
const SOURCE_QUALITY_ID = "source"

interface PlayerFrame {
  class?: string
  maxDisplayHeight?: string
  chromeSize?: "default" | "compact"
  aspectRatio: number
}

interface ClipPlayerProps extends PlayerFrame {
  row: Clip
  maxDisplayHeight: string
  retry: ReturnType<typeof useClipRetry>
  /**
   * The first frame (a screenshot: the image) is on screen, or there is
   * nothing to wait for: the clip has no playable media yet.
   */
  onFrameReady?: () => void
}

/** Only screenshots size the viewing frame to the source. */
export function clipPageAspectRatio(row: Clip) {
  return row.mediaKind === "image"
    ? mediaAspectRatio(row.width, row.height)
    : 16 / 9
}

function ClipPlayer(props: ClipPlayerProps) {
  const screenshotKey = () =>
    props.row.playbackContentType?.startsWith("image/") &&
    props.row.status === "ready"
      ? `${props.row.id}:${props.row.sourceVersion}`
      : null
  return (
    <Show
      when={screenshotKey()}
      keyed
      fallback={
        <ClipPlayback
          {...props}
          poster={clipThumbnail(props.row)}
          // The feed card's own candidate, already in the cache: the poster
          // only bridges the wait for the first frame.
          posterSrcSet={
            props.row.thumbKey
              ? clipThumbnailSrcSet(props.row.id, props.row.thumbVersion)
              : undefined
          }
          onPlayThreshold={() => recordClipViewBestEffort(props.row.id)}
          autoPlay
          enableHorizontalSeekShortcuts={false}
        />
      }
    >
      <ScreenshotPlayer {...props} />
    </Show>
  )
}

function ScreenshotPlayer(props: ClipPlayerProps) {
  // Nothing in a viewer scrolls under a screenshot, so the wheel zooms.
  const view = useImageZoom(undefined, { plainWheel: true })
  const [failed, setFailed] = createSignal(false)
  const [loaded, setLoaded] = createSignal(false)
  return (
    <div
      class={cn(
        "group/shot relative mx-auto w-full overflow-hidden bg-black",
        props.class,
      )}
      style={{
        "aspect-ratio": props.aspectRatio,
        "max-height": props.maxDisplayHeight,
        "max-width":
          props.maxDisplayHeight === "100%"
            ? undefined
            : `min(100%, calc(${props.maxDisplayHeight} * ${props.aspectRatio}))`,
      }}
    >
      <Show
        when={!failed()}
        fallback={
          <p role="alert" class="p-4 text-white">
            {t("Couldn't load screenshot")}
          </p>
        }
      >
        {/* The still stands in until the full screenshot has loaded. */}
        <Show when={!loaded() && clipThumbnail(props.row)}>
          {(src) => (
            <img
              src={src()}
              alt=""
              aria-hidden="true"
              class="pointer-events-none absolute inset-0 size-full object-contain"
            />
          )}
        </Show>
        <div
          ref={view.viewportRef}
          // Pans of a zoomed screenshot are not swipes between clips.
          data-zoomed={view.zoom() > 1 ? "" : undefined}
          class={cn(
            "absolute inset-0 grid touch-none place-items-center overflow-hidden",
            view.zoom() > 1
              ? "cursor-grab active:cursor-grabbing"
              : "cursor-zoom-in",
          )}
          onDblClick={(event) =>
            view.toggleZoomAt(event.clientX, event.clientY)
          }
          onPointerDown={(event) => view.startPan(event)}
          onPointerMove={(event) => view.movePan(event)}
          onPointerUp={(event) => view.endPan(event)}
          onPointerCancel={(event) => view.endPan(event)}
        >
          <div ref={view.contentRef} class="h-full w-full" style={view.style()}>
            <img
              src={clipSourceFileUrl(
                props.row.id,
                props.row.sourceVersion ?? undefined,
              )}
              alt={t("Screenshot")}
              class="h-full w-full object-contain"
              draggable={false}
              onLoad={() => {
                setLoaded(true)
                props.onFrameReady?.()
                recordClipViewBestEffort(props.row.id)
              }}
              onError={() => setFailed(true)}
            />
          </div>
        </div>
        {/* Zoom stays findable: it shows on hover, and stays while zoomed. */}
        <div
          class={cn(
            "pointer-events-none absolute inset-x-0 bottom-3 flex justify-center transition-opacity",
            view.zoom() > 1
              ? "opacity-100"
              : "opacity-0 group-hover/shot:opacity-100 has-[:focus-visible]:opacity-100",
          )}
        >
          <div
            class={
              view.zoom() > 1
                ? "pointer-events-auto"
                : "group-hover/shot:pointer-events-auto"
            }
          >
            <ImageZoomButtons
              zoom={view.zoom()}
              onChange={view.changeZoom}
              floating
            >
              {/* The buttons zoom without the slider if it fails to load. */}
              <Errored fallback={null}>
                <Loading fallback={null}>
                  <ImageZoomSlider
                    zoom={view.zoom()}
                    onChange={view.changeZoom}
                  />
                </Loading>
              </Errored>
            </ImageZoomButtons>
          </div>
        </div>
      </Show>
    </div>
  )
}

// The editor can show an unpublished screenshot with only the source and
// status fields. The viewers pass the complete clip, including encoding data.
type PlaybackMedia = Pick<
  Clip,
  "id" | "playbackContentType" | "sourceVersion" | "status" | "failureReason"
> &
  Partial<Clip>

function ClipPlayback(
  props: PlayerFrame & {
    row: PlaybackMedia
    poster?: string
    posterSrcSet?: string
    retry?: ClipPlayerProps["retry"]
    onPlayThreshold?: () => void
    onFrameReady?: () => void
    autoPlay?: boolean
    enableHorizontalSeekShortcuts?: boolean
  },
) {
  const media = merge(
    { renditions: [], durationMs: null, encodeProgress: 0, encodeStage: null },
    () => props.row,
  )
  const poster = () => props.poster
  const posterSizes = () =>
    props.posterSrcSet ? CLIP_GRID_THUMBNAIL_SIZES : undefined
  const seed = () => media.gameId ?? media.id

  // Poster shown while the clip has no playable media yet (processing/failed).
  const pendingPoster = useImageLoaded(poster)

  // Selection is scoped to the clip: the viewers reuse one ClipPlayer across
  // navigation, and a manual pin — or an automatic fallback — on one clip
  // must not carry over to the next. `pinned` marks a menu choice, which
  // opts that clip out of stall-based downgrades.
  const [selection, setSelection] = createSignal({
    clipId: "",
    name: "",
    pinned: false,
  })
  const scopedSelection = createMemo(() => {
    const current = selection()
    return current.clipId === media.id
      ? current
      : { clipId: media.id, name: "", pinned: false }
  })
  // The automatic pick's target, measured by the player once per clip and
  // raised on entering fullscreen. Never lowered: a resize doesn't reload.
  const [display, setDisplay] = createSignal({ clipId: "", height: 0 })
  const targetHeight = () => {
    const current = display()
    return current.clipId === media.id ? current.height : null
  }
  const reportDisplayHeight = (height: number, fullscreen: boolean) => {
    const current = targetHeight()
    if (current !== null && (!fullscreen || height <= current)) return
    setDisplay({ clipId: media.id, height })
  }
  const hdrDisplay = useMediaQuery("(dynamic-range: high)")
  const selectedQualityId = () => scopedSelection().name
  const pinQuality = (name: string) =>
    setSelection({ clipId: media.id, name, pinned: true })
  const fallbackQuality = (name: string) =>
    setSelection({ clipId: media.id, name, pinned: false })

  // v1 reports the playback type from the upload on, before a source is
  // published (pending, processing, failed uploads); a null `sourceVersion`
  // says there is no source to play yet.
  const remotelyPlayable = () =>
    media.renditions.length > 0 ||
    (Boolean(media.playbackContentType) && media.sourceVersion !== null)

  // Renditions follow the admin ladder's order, which both the quality menu
  // and stall fallback (one step down the list) rely on. Only renditions
  // carry a height: the source plays when picked from the menu, or when no
  // rendition can play.
  const sources = createMemo((): RenditionSource[] => [
    {
      name: SOURCE_QUALITY_ID,
      url: clipSourceFileUrl(media.id, media.sourceVersion ?? undefined),
      codecs: media.playbackCodecs ?? "",
      hdr: media.playbackHdr,
      contentType: media.playbackContentType ?? "video/mp4",
    },
    ...media.renditions
      .toSorted(
        (a, b) => compareRenditions(a, b) || Number(b.hdr) - Number(a.hdr),
      )
      .map((rendition) => ({
        name: rendition.name,
        url: clipRenditionFileUrl(media.id, rendition.name, rendition.version),
        codecs: rendition.codecs,
        hdr: rendition.hdr,
        height: rendition.height,
        contentType: "video/mp4",
      })),
  ])

  const playback = createMemo((): RenditionPlayback => ({
    ...resolvePlayback(sources(), selectedQualityId(), hdrDisplay(), {
      targetHeight: targetHeight(),
      saveData: prefersSavingData(),
    }),
    pinned: scopedSelection().pinned,
    onFallback: fallbackQuality,
    onDisplayHeight: reportDisplayHeight,
  }))

  const qualityOptions = createMemo(() =>
    playback().playable.map((source) => {
      if (source.name === SOURCE_QUALITY_ID) {
        return {
          id: source.name,
          label: source.hdr ? `${t("Source")} HDR` : t("Source"),
        }
      }
      const rendition = media.renditions.find(
        (candidate) => candidate.name === source.name,
      )
      return {
        id: source.name,
        label: rendition
          ? renditionQualityLabel(rendition, media.renditions)
          : source.name,
      }
    }),
  )

  // Without playable media there is no frame to wait for.
  createEffect(
    () => (remotelyPlayable() ? undefined : props.onFrameReady),
    (frameReady) => frameReady?.(),
  )

  const handlePlaybackError = (message: string) => {
    toast.error(message, {
      id: `clip-playback-${media.id}`,
      duration: 10_000,
    })
  }

  return (
    <Show
      when={remotelyPlayable()}
      fallback={
        <div
          class={props.class}
          style={{
            "aspect-ratio": props.aspectRatio,
            "max-height": props.maxDisplayHeight,
            width: props.maxDisplayHeight
              ? `min(100%, calc(${props.maxDisplayHeight} * ${props.aspectRatio}))`
              : undefined,
          }}
        >
          <div class="relative grid size-full place-items-center overflow-hidden text-sm text-white/80">
            <MediaPlaceholder
              seed={seed()}
              blurHash={media.thumbBlurHash}
              aspectRatio={props.aspectRatio}
              class={cn(
                "transition-opacity duration-200 ease-out",
                pendingPoster.loaded() ? "opacity-0" : "opacity-100",
              )}
            />
            <Show when={poster()}>
              {(src) => (
                <img
                  ref={pendingPoster.ref}
                  src={src()}
                  srcset={props.posterSrcSet}
                  sizes={posterSizes()}
                  alt=""
                  aria-hidden="true"
                  class="absolute inset-0 size-full object-contain"
                  decoding="async"
                  onLoad={pendingPoster.markLoaded}
                />
              )}
            </Show>
            <div aria-hidden="true" class="absolute inset-0 bg-black/45" />
            <div class="relative z-10 flex w-full max-w-xs flex-col items-center gap-3 px-6 text-center">
              <Show
                when={media.status === "failed"}
                fallback={
                  // The dimmed poster always says why it does not play;
                  // the stage and its progress bar load on top of that.
                  <Errored fallback={<ProcessingLabel />}>
                    <Loading fallback={<ProcessingLabel />}>
                      <ClipEncodeStatus media={media} />
                    </Loading>
                  </Errored>
                }
              >
                <span class="text-sm text-white/85">
                  {media.failureReason ?? t("Playback unavailable.")}
                </span>
                <Show when={props.retry?.canRetry()}>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => props.retry?.onRetry()}
                    disabled={props.retry?.retryPending()}
                  >
                    <RefreshCwIcon />
                    {props.retry?.retryPending() ? t("Retrying…") : t("Retry")}
                  </Button>
                </Show>
              </Show>
            </div>
          </div>
        </div>
      }
    >
      <VideoPlayer
        src={sources()[0]?.url ?? ""}
        renditionPlayback={playback()}
        poster={poster()}
        posterSrcSet={props.posterSrcSet}
        posterSizes={posterSizes()}
        posterBlurHash={media.thumbBlurHash}
        fallbackSeed={seed()}
        aspectRatio={props.aspectRatio}
        maxDisplayHeight={props.maxDisplayHeight}
        durationHint={
          media.durationMs !== null && media.durationMs > 0
            ? media.durationMs / 1000
            : undefined
        }
        chromeSize={props.chromeSize}
        class={props.class}
        // A re-trim rebases the clip's timeline under the same id; folding the
        // cut version into the identity turns that swap into a clean "new
        // media" reset instead of resuming the old playhead partway into the
        // new cut. Quality switches share the version and still resume.
        sourceIdentity={`${media.id}:${media.sourceVersion ?? ""}`}
        qualityOptions={qualityOptions()}
        selectedQualityId={playback().active?.name ?? selectedQualityId()}
        onSelectQuality={pinQuality}
        onPlayThreshold={props.onPlayThreshold}
        onFrameReady={props.onFrameReady}
        onPlaybackError={handlePlaybackError}
        autoPlay={props.autoPlay}
        enableHorizontalSeekShortcuts={props.enableHorizontalSeekShortcuts}
      />
    </Show>
  )
}

/** The viewer turned on the browser's data saver. */
function prefersSavingData(): boolean {
  // `navigator.connection` is Chromium-only and missing from the DOM typings.
  const browser: Navigator & { connection?: { saveData?: boolean } } = navigator
  return browser.connection?.saveData === true
}

function renditionQualityLabel(
  rendition: ClipRendition,
  renditions: readonly ClipRendition[],
): string {
  const range = rendition.hdr
    ? " HDR"
    : renditions.some((r) => r.hdr)
      ? " SDR"
      : ""
  const label = `${rendition.height}p${rendition.fps}fps${range}`
  if (!hasResolutionFpsTie(rendition, renditions)) return label
  const codec = renditionCodecLabel(rendition.codecs)
  return codec ? `${label} (${codec})` : label
}

function hasResolutionFpsTie(
  rendition: ClipRendition,
  renditions: readonly ClipRendition[],
): boolean {
  return renditions.some(
    (candidate) =>
      candidate.name !== rendition.name &&
      candidate.hdr === rendition.hdr &&
      candidate.height === rendition.height &&
      candidate.fps === rendition.fps,
  )
}

function renditionCodecLabel(codecs: string): string | null {
  const videoCodec = codecs
    .split(",")
    .map((codec) => codec.trim().toLowerCase())
    .find((codec) => !codec.startsWith("mp4a."))
  if (!videoCodec) return null
  if (videoCodec.startsWith("avc1.")) return "H.264"
  if (videoCodec.startsWith("hvc1.") || videoCodec.startsWith("hev1.")) {
    return "HEVC"
  }
  if (videoCodec.startsWith("av01.")) return "AV1"
  return videoCodec.toUpperCase()
}

export { ClipPlayer, ClipPlayback }
