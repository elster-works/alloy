import {
  createEffect,
  createMemo,
  createSignal,
  Errored,
  Loading,
  onSettled,
  Show,
} from "solid-js"

import { isApiError } from "@/api/client"
import { ownsKeyboardInput } from "@/components/video/video-keyboard"
import { t } from "@/i18n"
import {
  getClip,
  primeClipDetail,
  refreshShownClip,
  seedClipDetailInCache,
  useClipEncodePolling,
  type ClipRow,
} from "@/lib/clip-queries"
import {
  CLIP_GRID_THUMBNAIL_SIZES,
  clipThumbnail,
  clipThumbnailSrcSet,
} from "@/lib/clip-urls"
import { errorMessage } from "@/lib/error-message"
import { usePageTitle } from "@/lib/page-title"
import { Button } from "@/ui/components/button"
import {
  Dialog,
  DialogClose,
  DialogViewportContent,
} from "@/ui/components/dialog"
import { Spinner } from "@/ui/components/spinner"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { useMediaQuery } from "@/ui/hooks/use-media-query"
import { ChevronLeftIcon, ChevronRightIcon, XIcon } from "@/ui/icons"
import { cssVariables } from "@/ui/lib/css-properties"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

import { DeleteClipDialog, useClipDelete } from "./clip-delete"
import { ClipDetailsPanel } from "./clip-details-panel"
import {
  setActiveClipList,
  useActiveClipList,
  type ClipListContextValue,
} from "./clip-list-context"
import { ClipPlayer, clipPageAspectRatio } from "./clip-player"
import { MobileClipViewerBody } from "./clip-viewer-mobile"
import { useClipRetry } from "./use-clip-retry"
import { useViewerFocus } from "./use-viewer-focus"

/**
 * The clip and the list on screen. They outlive `clipId` so the viewer keeps
 * its content, arrows included, while it animates closed. `closes` is the
 * number of finished closes when this was taken: a finished close drops it.
 */
type ShownClip = {
  clipId: string | null
  list: ClipListContextValue | null
  closes: number
}

interface ClipViewerDialogProps {
  /** The target clip, or null while closing or closed. */
  clipId: string | null
  /** How to dismiss — typically clears the search param or navigates back. */
  onClose: () => void
  onNavigate: (clipId: string, gameSlug: string | null) => void
}

// Prev/next sit on the dimmed backdrop beside the sheet as bare chevrons,
// like the library editor's. h/w carry the lg: prefix so they beat the
// icon-size default; the buttons only render at lg+.
/**
 * How long the panel's own requests ("More clips") wait for the video's
 * first frame before they start anyway, for media that never plays.
 */
const SECONDARY_REQUESTS_FALLBACK_MS = 1500

const BACKDROP_ARROW_CLASS =
  "lg:h-12 lg:w-10 rounded-none border-transparent bg-transparent text-white/70 shadow-none drop-shadow-[0_1px_4px_rgba(0,0,0,0.95)] hover:border-transparent hover:bg-transparent hover:text-white [&_svg]:!size-8 [&_svg]:stroke-[2.5]"

export function ClipViewerDialog(props: ClipViewerDialogProps) {
  // Use lg breakpoint (1024px) so the mobile player covers the range where
  // the desktop grid/sidebar layout hasn't kicked in yet.
  const isDesktop = useMediaQuery("(min-width: 1024px)")
  const open = () => props.clipId !== null
  const activeList = useActiveClipList()
  const [closes, setCloses] = createSignal(0)

  const shown = createMemo<ShownClip>((previous) => {
    const finishedCloses = closes()
    const held =
      previous !== undefined && previous.closes === finishedCloses
        ? previous
        : null
    const clipId = props.clipId
    if (clipId === null) {
      return held ?? { clipId: null, list: null, closes: finishedCloses }
    }
    // Closing clears the active list a frame before `clipId` clears, so a
    // null list while open must not replace the one held for the close.
    return {
      clipId,
      list: activeList() ?? held?.list ?? null,
      closes: finishedCloses,
    }
  })
  const list = () => shown().list

  const closeViewer = () => {
    setActiveClipList(null)
    props.onClose()
  }

  const prev = createMemo(() => {
    const clipId = shown().clipId
    return clipId ? (list()?.prevOf(clipId) ?? null) : null
  })
  const next = createMemo(() => {
    const clipId = shown().clipId
    return clipId ? (list()?.nextOf(clipId) ?? null) : null
  })

  const navigateTo = (row: ClipRow) => {
    primeClipDetail(row)
    props.onNavigate(row.id, row.gameRef?.slug ?? null)
  }

  const onKey = (event: KeyboardEvent) => {
    if (event.defaultPrevented) return
    if (isEditableKeyTarget(event.target)) return
    const previous = prev()
    const following = next()
    if (event.key === "ArrowLeft" && previous) {
      event.preventDefault()
      navigateTo(previous)
    } else if (event.key === "ArrowRight" && following) {
      event.preventDefault()
      navigateTo(following)
    }
  }
  // Listens as the event bubbles, after the focused control had its turn.
  useEventListener(window, "keydown", onKey, false, open)

  // Neighbours' list rows stand in for their details, so stepping to one
  // renders at once; its detail is fetched when it is shown. Compared by
  // id: a list refresh hands out new entry objects for the same clips.
  const neighbours = createMemo<(ClipRow | null)[]>(
    () => (open() ? [prev(), next()] : []),
    {
      equals: (a, b) =>
        a.length === b.length && a.every((entry, i) => entry?.id === b[i]?.id),
    },
  )
  createEffect(neighbours, (rows) => {
    for (const row of rows) {
      if (row) seedClipDetailInCache(row)
    }
  })

  // The paged list fetches its next page before the viewer reaches its end.
  createEffect(
    () => ({ clipId: open() ? shown().clipId : null, list: list() }),
    ({ clipId, list }) => {
      if (!clipId || !list) return
      // Run after the effect, as a handler would: it reads the list's state.
      queueMicrotask(() => list.loadMoreNear(clipId))
    },
  )

  // The content mounts a microtask after the dialog opens, not in the same
  // flush. UI SDK (0.1.0-beta.24) binding a modal's content before it has
  // handled the open re-shows the layer from inside its own setup and loses
  // the cleanup that lifts `inert` off the page, which left the page dead
  // after a second open of a cached clip. Held content (a close still
  // animating, a reopen during it) stays mounted; a finished close resets it.
  const [contentReady, setContentReady] = createSignal(false)
  createEffect(open, (isOpen) => {
    if (!isOpen) return
    let live = true
    queueMicrotask(() => {
      if (live) setContentReady(true)
    })
    return () => {
      live = false
    }
  })

  return (
    <Dialog
      open={open()}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) closeViewer()
      }}
      onOpenChangeComplete={(nextOpen) => {
        if (nextOpen) return
        // UI SDK reports this from inside its own effect; writing a tick
        // later keeps it from relaying the route change that closed us.
        queueMicrotask(() => {
          setCloses((count) => count + 1)
          setContentReady(false)
        })
      }}
    >
      <Show when={contentReady() && shown().clipId}>
        {(clipId) => (
          <Errored fallback={viewerErrorView(closeViewer)}>
            <Loading fallback={<ClipViewerDialogFallback />}>
              <ClipViewerContent
                clipId={clipId()}
                open={open()}
                isDesktop={isDesktop()}
                onDeleted={closeViewer}
                prev={prev()}
                next={next()}
                onNavigate={navigateTo}
              />
            </Loading>
          </Errored>
        )}
      </Show>
    </Dialog>
  )
}

function isEditableKeyTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  return ownsKeyboardInput(target) || tag === "BUTTON" || tag === "A"
}

export interface ClipViewerBodyProps {
  /** Fires after the clip is deleted — used to dismiss the dialog. */
  onDeleted: () => void
  prev: ClipRow | null
  next: ClipRow | null
  onNavigate: (row: ClipRow) => void
}

/**
 * Reads the clip. Stepping to another clip keeps this one on screen until
 * the next has loaded (the boundary above shows its fallback only before the
 * first clip renders); a clip that is still encoding re-polls.
 */
function ClipViewerContent(
  props: ClipViewerBodyProps & {
    clipId: string
    /** False while the viewer animates closed. */
    open: boolean
    isDesktop: boolean
  },
) {
  // Closing stops reading the clip and keeps the last one on screen, so a
  // clip deleted from the viewer isn't refetched (and found missing) by the
  // navigation that closes it.
  const clip = createMemo<ClipRow>((previous) =>
    props.open || previous === undefined ? getClip(props.clipId) : previous,
  )
  useClipEncodePolling(clip)
  usePageTitle(() => (props.open ? clip().title : null), "clip")
  // Keyed on the clip read, so it runs once a clip is on screen and a
  // stand-in (the card's list row) stays there while the full detail, with
  // `mentions`, is fetched.
  createEffect(
    () => (props.open ? clip().id : null),
    (clipId) => {
      if (clipId) refreshShownClip(clipId)
    },
  )
  return (
    <Show
      when={props.isDesktop}
      fallback={<MobileClipViewerBody {...props} row={clip()} />}
    >
      <ClipViewerDialogBody {...props} row={clip()} />
    </Show>
  )
}

function ClipViewerDialogBody(props: ClipViewerBodyProps & { row: ClipRow }) {
  let media: HTMLDivElement | undefined
  const initialFocus = useViewerFocus(
    () => props.row.id,
    () => media,
  )
  const deleteFlow = useClipDelete({
    row: () => props.row,
    onDeleted: () => props.onDeleted(),
  })
  const retry = useClipRetry(() => props.row)

  // The panel's own requests wait for the clip's first frame, so they don't
  // compete with the video on the link, or for a fallback timer when it
  // cannot play. Holds the id of the clip they may start for.
  const [secondaryFor, setSecondaryFor] = createSignal<string | null>(null)
  createEffect(
    () => props.row.id,
    (clipId) => {
      // A clip stepped away from and back to waits for its frame again.
      setSecondaryFor(null)
      const timer = window.setTimeout(
        () => setSecondaryFor(clipId),
        SECONDARY_REQUESTS_FALLBACK_MS,
      )
      return () => window.clearTimeout(timer)
    },
  )

  const aspectRatio = () => clipPageAspectRatio(props.row)
  const arrow = (direction: "prev" | "next") => {
    const previous = direction === "prev"
    return (
      <Button
        type="button"
        variant="ghost"
        size="icon"
        onClick={() => {
          const row = props[direction]
          if (row) props.onNavigate(row)
        }}
        aria-label={previous ? t("Previous clip") : t("Next clip")}
        disabled={!props[direction]}
        class={cn(
          "absolute top-1/2 z-40 -translate-y-1/2",
          previous ? "right-full mr-3" : "left-full ml-3",
          BACKDROP_ARROW_CLASS,
          "hidden disabled:invisible lg:inline-flex",
        )}
      >
        {previous ? <ChevronLeftIcon /> : <ChevronRightIcon />}
      </Button>
    )
  }

  return (
    <DialogViewportContent
      initialFocus={initialFocus}
      style={cssVariables({
        "--clip-modal-margin-x": "24px",
        "--clip-modal-margin-y": "40px",
        "--clip-modal-nav-gutter": "64px",
        "--clip-modal-sidebar": "clamp(360px, 24vw, 420px)",
        "--clip-modal-ratio": aspectRatio(),
        // The media sets the sheet's height, so it can use all of it.
        "--clip-modal-media-height":
          "calc(100dvh - var(--clip-modal-margin-y)*2)",
      })}
      class={cn(
        // Below lg this branch is normally hidden by MobileClipViewerBody, but
        // we keep a sensible fallback in case the breakpoint check disagrees.
        "h-auto max-h-[calc(100dvh-32px)] w-[calc(100dvw-32px)] overflow-visible rounded-xl bg-surface",
        // Theater sheet: as wide as the side arrows leave room for, or as wide
        // as a 16:9 player of the tallest media height plus the clip's panel,
        // whichever is narrower. The media sets the height; the panel
        // scrolls beside it.
        "lg:h-auto lg:max-h-[calc(100dvh-var(--clip-modal-margin-y)*2)]",
        "lg:w-[min(calc(100dvw-var(--clip-modal-margin-x)*2-var(--clip-modal-nav-gutter)*2),calc(var(--clip-modal-media-height)*16/9+var(--clip-modal-sidebar)))]",
      )}
    >
      {arrow("prev")}
      {arrow("next")}
      <div class="bg-surface flex h-full min-h-0 flex-col overflow-hidden rounded-xl lg:max-h-[calc(100dvh-var(--clip-modal-margin-y)*2)]">
        {/* Each clip gets its own panel and player. */}
        <Show when={props.row.id} keyed>
          <ClipDetailsPanel
            media={
              <div class="relative isolate flex items-center justify-center overflow-hidden bg-black">
                {/* A blurred wash of the clip's own still fills the bands a
                    taller dialog leaves around the video, instead of flat
                    black. The card's `srcset` and `sizes` reuse the still
                    the card loaded. */}
                <Show when={clipThumbnail(props.row, 320)}>
                  {(src) => (
                    <img
                      src={src()}
                      srcset={clipThumbnailSrcSet(
                        props.row.id,
                        props.row.thumbVersion,
                      )}
                      sizes={CLIP_GRID_THUMBNAIL_SIZES}
                      alt=""
                      aria-hidden="true"
                      decoding="async"
                      class="pointer-events-none absolute inset-0 -z-10 size-full scale-125 object-cover opacity-45 blur-3xl"
                    />
                  )}
                </Show>
                <div
                  ref={(element) => (media = element)}
                  tabindex={-1}
                  class={cn(
                    "relative w-full overflow-hidden outline-none",
                    props.row.mediaKind === "image" &&
                      "lg:h-(--clip-modal-media-height) lg:aspect-auto",
                  )}
                  style={{ "aspect-ratio": aspectRatio() }}
                >
                  <ClipPlayer
                    row={props.row}
                    retry={retry}
                    onFrameReady={() => setSecondaryFor(props.row.id)}
                    aspectRatio={aspectRatio()}
                    maxDisplayHeight={
                      props.row.mediaKind === "image"
                        ? "var(--clip-modal-media-height)"
                        : "100%"
                    }
                    class="h-full w-full overflow-hidden rounded-lg shadow-[0_30px_90px_-42px_rgba(0,0,0,0.92)] ring-1 ring-white/10 ring-inset lg:rounded-none lg:shadow-none lg:ring-0"
                  />
                </div>
              </div>
            }
            row={props.row}
            loadSecondary={secondaryFor() === props.row.id}
            onRequestDelete={deleteFlow.openDialog}
            deletePending={deleteFlow.pending()}
            onNavigate={props.onNavigate}
            closeAction={
              <DialogClose
                aria-label={t("Close")}
                render={(closeProps) => (
                  <Button
                    {...closeProps}
                    type="button"
                    variant="ghost"
                    size="icon"
                  />
                )}
              >
                <XIcon class="size-4" />
              </DialogClose>
            }
          />
        </Show>
      </div>
      <DeleteClipDialog flow={deleteFlow} />
    </DialogViewportContent>
  )
}

function ClipViewerDialogFallback() {
  return (
    <DialogViewportContent class="grid place-items-center">
      <div class="bg-surface flex h-full w-full flex-col items-center justify-center gap-3">
        <Spinner class="size-5" />
      </div>
    </DialogViewportContent>
  )
}

/** A clip the viewer can't see, or one that no longer exists. */
function isUnavailable(error: unknown): boolean {
  return isApiError(error) && [401, 403, 404].includes(error.status)
}

/** The viewer's `<Errored>` fallback, made outside the component body. */
function viewerErrorView(onUnavailable: () => void) {
  return (error: () => unknown, reset: () => void) => (
    <ClipViewerDialogError
      error={error()}
      onRetry={reset}
      onUnavailable={onUnavailable}
    />
  )
}

/**
 * The viewer's read failed. An unavailable clip closes the viewer with the
 * permalink route's toast; anything else offers a retry in place.
 */
function ClipViewerDialogError(props: {
  error: unknown
  onRetry: () => void
  onUnavailable: () => void
}) {
  onSettled(() => {
    if (!isUnavailable(props.error)) return
    // The fixed id keeps a repeated load from stacking duplicate toasts.
    toast.error(t("This clip is no longer available."), {
      id: "clip-unavailable",
    })
    props.onUnavailable()
  })
  return (
    <Show
      when={!isUnavailable(props.error)}
      fallback={<ClipViewerDialogFallback />}
    >
      <DialogViewportContent class="grid place-items-center">
        <div class="bg-surface flex h-full w-full flex-col items-center justify-center gap-3 p-6 text-center">
          <p class="text-foreground-muted text-sm" role="alert">
            {errorMessage(props.error, t("Something went wrong"))}
          </p>
          <Button variant="outline" size="sm" onClick={() => props.onRetry()}>
            {t("Retry")}
          </Button>
        </div>
      </DialogViewportContent>
    </Show>
  )
}
