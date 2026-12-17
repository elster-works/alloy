import type { JSX } from "@solidjs/web"
import { createSignal, onSettled, Show } from "solid-js"

import { teardownVideoElement } from "@/lib/video-events"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import {
  CLIP_MEDIA_BACKGROUND_CLASS,
  CLIP_MEDIA_CLASS,
  CLIP_VIDEO_MEDIA_CLASS,
} from "@/ui/lib/media-frame"
import { cn } from "@/ui/lib/utils"

import type { VideoMouseEvent } from "./video-player-types"

type VideoHandler<E extends Event = Event> = JSX.EventHandler<
  HTMLVideoElement,
  E
>

type VideoFrameProps = {
  videoRef: (element: HTMLVideoElement) => void
  mediaUrl: string | null
  poster?: string
  posterSrcSet?: string
  posterSizes?: string
  posterBlurHash?: string | null
  fallbackSeed: string | number
  aspectRatio?: number
  placeholderVisible: boolean
  posterVisible: boolean
  onPointerDown: VideoHandler<PointerEvent>
  onClick?: (event: VideoMouseEvent) => void
  onLoadedMetadata: VideoHandler
  onLoadedData: VideoHandler
  onCanPlay: VideoHandler
  onWaiting: VideoHandler
  onStalled: VideoHandler
  onPlaying: VideoHandler
  onDurationChange: VideoHandler
  onTimeUpdate: VideoHandler
  onProgress: VideoHandler
  onPlay: VideoHandler
  onPause: VideoHandler
  onEnded: VideoHandler
  onError: VideoHandler
  /** The element is going away mid-playback. */
  onDetachWhilePlaying?: () => void
}

const PLACEHOLDER_GRACE_MS = 200

/**
 * The media layers. `muted`, `volume` and `playbackRate` are element
 * properties, not attributes, so the player writes them on the element
 * itself rather than through this markup.
 */
export function VideoFrame(props: VideoFrameProps) {
  const posterImage = useImageLoaded(() => props.poster)
  const [graceElapsed, setGraceElapsed] = createSignal(false)
  let video: HTMLVideoElement | undefined
  // Set once a source assigned before mounting has been restarted.
  let mounted = false

  // Hold the placeholder back for a grace window: local files and cached
  // sources paint their first frame within it, and flashing the gradient for
  // that blink is worse than showing the container background.
  onSettled(() => {
    // The template clone sets `src` before the element joins the document,
    // and Chromium never fetches a source assigned in the inert template
    // document. Restart the load once mounted when that happened.
    if (
      video?.getAttribute("src") &&
      video.networkState === HTMLMediaElement.NETWORK_NO_SOURCE
    ) {
      video.load()
    }
    mounted = true
    const timer = window.setTimeout(
      () => setGraceElapsed(true),
      PLACEHOLDER_GRACE_MS,
    )
    return () => {
      window.clearTimeout(timer)
      if (!video) return
      // A detached element's `pause` never reaches the player, so a shell
      // switch mid-playback would leave it marked as playing.
      if (!video.paused) {
        video.pause()
        props.onDetachWhilePlaying?.()
      }
      // Detach the source so the element stops downloading.
      teardownVideoElement(video)
    }
  })

  // Hold the blurhash only until the poster is painted (or, posterless, until
  // the first video frame); showing it under a not-yet-decoded poster is the
  // flash we're avoiding.
  const blurHashVisible = () =>
    props.placeholderVisible && !posterImage.loaded() && graceElapsed()

  return (
    <>
      <div
        aria-hidden="true"
        class={cn("absolute inset-0", CLIP_MEDIA_BACKGROUND_CLASS)}
      />
      <video
        ref={(element) => {
          video = element
          props.videoRef(element)
        }}
        src={props.mediaUrl ?? undefined}
        playsinline
        preload="metadata"
        onPointerDown={(event) => props.onPointerDown(event)}
        onClick={(event) => props.onClick?.(event)}
        onLoadedMetadata={(event) => props.onLoadedMetadata(event)}
        onLoadedData={(event) => props.onLoadedData(event)}
        onCanPlay={(event) => props.onCanPlay(event)}
        onWaiting={(event) => props.onWaiting(event)}
        onStalled={(event) => props.onStalled(event)}
        onPlaying={(event) => props.onPlaying(event)}
        onDurationChange={(event) => props.onDurationChange(event)}
        onTimeUpdate={(event) => props.onTimeUpdate(event)}
        onProgress={(event) => props.onProgress(event)}
        onPlay={(event) => props.onPlay(event)}
        onPause={(event) => props.onPause(event)}
        onEnded={(event) => props.onEnded(event)}
        onError={(event) => {
          // Outside the document every source fails at once as "not
          // supported" (see above), and the viewer can build a copy of
          // the player that never enters it. Reported, those failures
          // walk the fallback through every tier and end in an error
          // toast over a video that plays. `load()` clears `error`, so an
          // event queued before the restart is dropped as well.
          const element = event.currentTarget
          if (!mounted || !element.isConnected || !element.error) return
          props.onError(event)
        }}
        // A non-zero clip region keeps Chromium from painting promoted video
        // layers past the rounded viewport. The shared media overscan hides
        // the inset itself.
        class={cn("block", CLIP_VIDEO_MEDIA_CLASS)}
      />
      <MediaPlaceholder
        seed={props.fallbackSeed}
        blurHash={props.posterBlurHash}
        aspectRatio={props.aspectRatio}
        class={cn(
          "pointer-events-none transition-opacity duration-200 ease-out",
          blurHashVisible() ? "opacity-100" : "opacity-0",
        )}
      />
      {/* The poster overlays the video (it must paint on top of the element's
          opaque background) and fades out once a real frame has decoded, so a
          source swap shows the thumbnail instead of a black box. It only
          becomes visible once decoded so the blurhash isn't replaced by an
          empty frame mid-load. Each poster gets its own element: a reused one
          would fade the next clip's still in from the previous clip's hidden
          poster, flashing the frame behind it. */}
      <Show when={props.poster} keyed>
        {(poster) => (
          <img
            ref={posterImage.ref}
            src={poster}
            srcset={props.posterSrcSet}
            sizes={props.posterSrcSet ? props.posterSizes : undefined}
            alt=""
            aria-hidden="true"
            class={cn(
              CLIP_MEDIA_CLASS,
              "pointer-events-none transition-opacity duration-200 ease-out",
              props.posterVisible && posterImage.loaded()
                ? "opacity-100"
                : "opacity-0",
            )}
            decoding="async"
            fetchpriority="high"
            onLoad={posterImage.markLoaded}
          />
        )}
      </Show>
    </>
  )
}
