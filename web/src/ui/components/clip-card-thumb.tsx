import type { JSX } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  createSignal,
  onSettled,
  Show,
} from "solid-js"

import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { isPlainPrimaryClick } from "@/ui/lib/link-click"
import {
  CLIP_MEDIA_CLASS,
  CLIP_MEDIA_ROUNDED_CLASS,
  CLIP_MEDIA_VIEWPORT_CLASS,
} from "@/ui/lib/media-frame"
import { cn } from "@/ui/lib/utils"

const HOVER_PREVIEW_DELAY_MS = 250

interface ClipCardThumbProps {
  /** Fills the frame's letterbox bands with a blurred copy of the still. */
  fillBands?: boolean
  /** Exclude ambient cookies when the media lives on the desktop host. */
  anonymousMedia?: boolean
  title: string
  thumbnail: string | undefined
  /** `srcset` for `thumbnail`. */
  thumbnailSrcSet?: string | undefined
  /** `sizes` for `thumbnailSrcSet`. */
  thumbnailSizes?: string | undefined
  thumbnailBlurHash: string | null | undefined
  fallbackSeed: string | number
  streamUrl: string | undefined
  onClick?: () => void
  /**
   * With `onClick`, renders the surface as a link to this URL. Plain primary
   * clicks run `onClick`; other clicks follow the link.
   */
  href?: string
  onIntent?: () => void
  onPreviewError?: (cause: unknown) => void
  label?: string
  /** Short overlay in the bottom-right corner, such as a clip's duration. */
  badge?: string
  /** Status overlay in the top-left corner, such as "Unlisted". */
  tag?: JSX.Element
}

export function ClipCardThumb(props: ClipCardThumbProps) {
  let video: HTMLVideoElement | undefined
  let timer: number | null = null
  // Plain flags, not signals: they gate imperative media calls and never
  // drive rendering on their own.
  let hovered = false
  let shouldPreview = false
  let preloadedThumbnail: string | null = null
  const [previewing, setPreviewing] = createSignal(false)
  const [previewMounted, setPreviewMounted] = createSignal(false)
  const [failedThumbnails, setFailedThumbnails] = createSignal<
    readonly string[]
  >([])
  const [pointerActivated, setPointerActivated] = createSignal(false)

  onSettled(() => () => {
    if (timer !== null) window.clearTimeout(timer)
  })

  const canPreview = () => Boolean(props.streamUrl)

  const activeThumbnail = createMemo(() => {
    const src = props.thumbnail
    return src && !failedThumbnails().includes(src) ? src : undefined
  })
  const image = useImageLoaded(activeThumbnail)
  const thumbnailLoaded = () => image.loaded()

  const preloadThumbnail = () => {
    const src = activeThumbnail()
    if (!src) return
    if (preloadedThumbnail === src) return
    preloadedThumbnail = src
    const preload = new Image()
    if (props.anonymousMedia) preload.crossOrigin = "anonymous"
    preload.decoding = "async"
    preload.src = src
  }

  const revealPreview = () => {
    const v = video
    if (!v || !hovered || !shouldPreview || v.paused) return

    if ("requestVideoFrameCallback" in v) {
      v.requestVideoFrameCallback(() => {
        if (hovered && shouldPreview && !v.paused) setPreviewing(true)
      })
      return
    }

    setPreviewing(true)
  }

  // The effect below hands in the value it tracked; the hover timer runs
  // outside any reactive scope and reads the prop itself.
  const startPreview = (streamUrl = props.streamUrl) => {
    const v = video
    if (!v || !streamUrl || !hovered || !shouldPreview) return

    if (!v.paused) {
      revealPreview()
      return
    }

    // The source only attaches once the hover dwell elapses, so a quick
    // pointer pass across the grid never starts a download.
    if (v.getAttribute("src") !== streamUrl) {
      v.src = streamUrl
      v.load()
    }
    if (v.readyState < HTMLMediaElement.HAVE_METADATA) return

    v.currentTime = 0
    void v
      .play()
      .then(revealPreview)
      .catch((cause: unknown) => {
        // Leaving mid-load aborts the play request; that is not an error.
        if (!shouldPreview) return
        props.onPreviewError?.(cause)
        setPreviewing(false)
      })
  }

  // The video mounts on the first hover; start it once it exists, and again
  // if the source changes underneath a hover.
  createEffect(
    () => [previewMounted(), props.streamUrl] as const,
    ([mounted, streamUrl]) => {
      if (!mounted || !hovered) return
      startPreview(streamUrl)
    },
  )

  const schedulePreview = () => {
    if (!canPreview()) return
    hovered = true
    setPreviewMounted(true)
    if (timer !== null) window.clearTimeout(timer)
    timer = window.setTimeout(() => {
      shouldPreview = true
      startPreview()
    }, HOVER_PREVIEW_DELAY_MS)
  }

  const cancelPreview = () => {
    hovered = false
    shouldPreview = false
    if (timer !== null) {
      window.clearTimeout(timer)
      timer = null
    }
    const v = video
    if (v) {
      v.pause()
      // Detaching the source aborts the in-flight download; abandoned
      // previews would otherwise keep buffering in the background.
      v.removeAttribute("src")
      v.load()
    }
    setPreviewing(false)
  }

  const interactive = () => Boolean(props.onClick)
  const surfaceClass = () =>
    cn(
      "group/clip-thumb w-full appearance-none rounded-none border-0 p-0 text-left md:rounded-lg",
      CLIP_MEDIA_VIEWPORT_CLASS,
      "transition-[transform] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
      interactive() &&
        "cursor-pointer focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset focus-visible:outline-none data-[pointer-activated=true]:focus-visible:ring-0",
    )
  const hoverHandlers = {
    onPointerEnter: (event: PointerEvent) => {
      props.onIntent?.()
      preloadThumbnail()
      if (event.pointerType === "touch") return
      schedulePreview()
    },
    onPointerDown: () => {
      setPointerActivated(true)
      props.onIntent?.()
      preloadThumbnail()
    },
    onKeyDown: () => {
      setPointerActivated(false)
    },
    onPointerLeave: cancelPreview,
    onFocus: () => {
      props.onIntent?.()
      preloadThumbnail()
    },
    onBlur: () => {
      setPointerActivated(false)
      cancelPreview()
    },
  }

  const body = () => (
    <div
      class={cn(
        "absolute inset-0 max-md:rounded-none max-md:[clip-path:none]",
        CLIP_MEDIA_ROUNDED_CLASS,
      )}
    >
      <MediaPlaceholder
        seed={props.fallbackSeed}
        blurHash={props.thumbnailBlurHash}
        // Anything painted under the still tints its antialiased corner
        // pixels, so drop the placeholder once the still has faded in.
        class={cn(
          "transition-opacity duration-0",
          thumbnailLoaded() && !previewing() && "opacity-0 delay-200",
        )}
      />

      <Show when={props.fillBands && thumbnailLoaded() && activeThumbnail()}>
        {(src) => (
          <img
            crossorigin={props.anonymousMedia ? "anonymous" : undefined}
            src={src()}
            alt=""
            aria-hidden="true"
            decoding="async"
            class="pointer-events-none absolute inset-0 size-full scale-125 object-cover opacity-50 blur-2xl"
          />
        )}
      </Show>
      <Show when={activeThumbnail()}>
        {(src) => (
          <img
            ref={image.ref}
            crossorigin={props.anonymousMedia ? "anonymous" : undefined}
            src={src()}
            srcset={props.thumbnailSrcSet}
            sizes={props.thumbnailSizes}
            alt={props.title}
            class={cn(
              CLIP_MEDIA_CLASS,
              "transition-opacity duration-200 ease-out",
              // Hide the still while the preview plays; the contained video box
              // can be sub-pixel smaller than the thumbnail, which otherwise
              // leaves a sliver of the thumbnail visible along the edges.
              thumbnailLoaded() && !previewing() ? "opacity-100" : "opacity-0",
            )}
            loading="lazy"
            decoding="async"
            onLoad={() => image.markLoaded()}
            onError={() => {
              // Leaves the placeholder on its own.
              const failed = src()
              setFailedThumbnails((list) => [...list, failed])
            }}
          />
        )}
      </Show>

      <Show when={canPreview() && previewMounted()}>
        <video
          crossorigin={props.anonymousMedia ? "anonymous" : undefined}
          ref={(el) => {
            video = el
            // The attribute alone sets `defaultMuted`; autoplay policies look
            // at the property.
            el.muted = true
          }}
          muted
          loop
          playsinline
          preload="auto"
          onLoadedMetadata={() => startPreview()}
          onLoadedData={() => startPreview()}
          onCanPlay={() => startPreview()}
          onPlaying={revealPreview}
          onTimeUpdate={revealPreview}
          aria-hidden="true"
          class={cn(
            CLIP_MEDIA_CLASS,
            "transition-opacity duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            previewing() ? "opacity-100" : "pointer-events-none opacity-0",
          )}
        />
      </Show>
      <Show when={props.badge}>
        <span
          aria-hidden="true"
          class={cn(
            "pointer-events-none absolute right-2 bottom-2 z-10 rounded-md bg-black/75 px-1.5 py-0.5",
            "text-xs leading-4 font-semibold text-white tabular-nums",
            // Small list thumbnails get a smaller pill.
            "group-data-[compact=true]/clip-card:right-1 group-data-[compact=true]/clip-card:bottom-1 group-data-[compact=true]/clip-card:rounded-sm group-data-[compact=true]/clip-card:px-1 group-data-[compact=true]/clip-card:py-0 group-data-[compact=true]/clip-card:text-2xs",
            "transition-opacity duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            previewing() && "opacity-0",
          )}
        >
          {props.badge}
        </span>
      </Show>
      <Show when={props.tag}>
        <span
          class={cn(
            "pointer-events-none absolute top-2 left-2 z-10 inline-flex items-center gap-1 rounded-md bg-black/75 px-1.5 py-0.5",
            "text-xs leading-4 font-semibold text-white [&_svg]:size-3",
          )}
        >
          {props.tag}
        </span>
      </Show>
      {/* A hairline keeps dark stills from melting into the page. */}
      <span
        aria-hidden="true"
        class="pointer-events-none absolute inset-0 rounded-[inherit] ring-1 ring-white/[0.1] ring-inset max-md:hidden"
      />
    </div>
  )

  return (
    <Show
      when={props.onClick && props.href}
      fallback={
        <Show
          when={interactive()}
          fallback={
            <div class={surfaceClass()} {...hoverHandlers}>
              {body()}
            </div>
          }
        >
          <button
            type="button"
            onClick={() => props.onClick?.()}
            aria-label={props.label}
            data-pointer-activated={pointerActivated() ? "true" : undefined}
            class={surfaceClass()}
            {...hoverHandlers}
          >
            {body()}
          </button>
        </Show>
      }
    >
      <a
        href={props.href}
        onClick={(event) => {
          if (!isPlainPrimaryClick(event)) return
          event.preventDefault()
          props.onClick?.()
        }}
        aria-label={props.label}
        data-pointer-activated={pointerActivated() ? "true" : undefined}
        class={cn(surfaceClass(), "block")}
        {...hoverHandlers}
      >
        {body()}
      </a>
    </Show>
  )
}
