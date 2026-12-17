import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, onSettled, Show } from "solid-js"

import { teardownVideoElement } from "@/lib/video-events"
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
  title: string
  thumbnail: string | undefined
  /** Low-res thumbnail (`w=320`) used for blurred letterbox washes. */
  blurThumbnail?: string | undefined
  /** `srcset` for `thumbnail`. */
  thumbnailSrcSet?: string | undefined
  /** `sizes` for `thumbnailSrcSet`. */
  thumbnailSizes?: string | undefined
  /** Above-the-fold card: fetch eagerly at high priority instead of lazy. */
  priority?: boolean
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
  let timer: number | undefined
  const [dwelled, setDwelled] = createSignal(false)
  const [previewing, setPreviewing] = createSignal(false)
  const [failedThumbnails, setFailedThumbnails] = createSignal<
    readonly string[]
  >([])
  const [pointerActivated, setPointerActivated] = createSignal(false)

  onSettled(() => () => window.clearTimeout(timer))

  const activeThumbnail = createMemo(() => {
    const src = props.thumbnail
    return src && !failedThumbnails().includes(src) ? src : undefined
  })
  const image = useImageLoaded(activeThumbnail)
  // Trigger data prefetch on hover/focus without downloading the unresized
  // full-resolution JPEG behind the card's responsive `srcset`.
  const intent = () => {
    props.onIntent?.()
  }

  const cancelPreview = () => {
    window.clearTimeout(timer)
    setDwelled(false)
  }

  // Mount only after a sustained hover. Each source gets one play request,
  // even when a rejected request is followed by more readiness events.
  const previewVideo = (src: string) => {
    let video: HTMLVideoElement | undefined
    onSettled(() => {
      const node = video
      if (!node) return
      let active = true
      const reveal = () => {
        if (active && !node.paused) setPreviewing(true)
      }
      node.muted = true
      void node.play().then(
        () => {
          if (!active) return
          if ("requestVideoFrameCallback" in node)
            node.requestVideoFrameCallback(reveal)
          else reveal()
        },
        (cause: unknown) => {
          if (active) props.onPreviewError?.(cause)
        },
      )
      return () => {
        active = false
        node.pause()
        teardownVideoElement(node)
        setPreviewing(false)
      }
    })
    return (
      <video
        ref={(el) => (video = el)}
        src={src}
        muted
        loop
        playsinline
        preload="metadata"
        aria-hidden="true"
        class={cn(
          CLIP_MEDIA_CLASS,
          "transition-opacity duration-[var(--duration-fast)] ease-[var(--ease-out)]",
          previewing() ? "opacity-100" : "pointer-events-none opacity-0",
        )}
      />
    )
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
      intent()
      if (event.pointerType === "touch" || !props.streamUrl) return
      window.clearTimeout(timer)
      timer = window.setTimeout(() => setDwelled(true), HOVER_PREVIEW_DELAY_MS)
    },
    onPointerDown: () => {
      setPointerActivated(true)
      intent()
    },
    onKeyDown: () => {
      setPointerActivated(false)
    },
    onPointerLeave: cancelPreview,
    onFocus: intent,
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
      <Show when={!image.loaded() || previewing()}>
        <MediaPlaceholder
          seed={props.fallbackSeed}
          blurHash={props.thumbnailBlurHash}
        />
      </Show>

      <Show
        when={
          props.fillBands &&
          image.loaded() &&
          (props.blurThumbnail ?? activeThumbnail())
        }
      >
        {(src) => (
          <img
            src={src()}
            alt=""
            aria-hidden="true"
            loading="lazy"
            decoding="async"
            class="pointer-events-none absolute inset-0 size-full scale-125 object-cover opacity-50 blur-2xl"
          />
        )}
      </Show>
      <Show when={activeThumbnail()}>
        {(src) => (
          <img
            ref={image.ref}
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
              image.loaded() && !previewing() ? "opacity-100" : "opacity-0",
            )}
            loading={props.priority ? "eager" : "lazy"}
            fetchpriority={props.priority ? "high" : undefined}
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

      <Show when={dwelled() && props.streamUrl} keyed>
        {previewVideo}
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
      {/* A plain click runs `onClick`, so hover and focus don't preload the
          link's route; `onIntent` warms what the click needs instead. */}
      <a
        href={props.href}
        preload="false"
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
