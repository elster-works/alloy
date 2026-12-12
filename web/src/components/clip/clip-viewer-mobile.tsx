import { useNavigate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onSettled, Show } from "solid-js"

import { DeleteClipDialog } from "@/components/routes/library/library-delete-dialog"
import { t } from "@/i18n"
import { gameHref } from "@/lib/app-paths"
import {
  readSessionStorageItem,
  writeSessionStorageItem,
} from "@/lib/browser-storage"
import { clipGameLabel } from "@/lib/clip-format"
import { reannounceClip, type ClipRow } from "@/lib/clip-queries"
import { clipThumbnailUrl } from "@/lib/clip-urls"
import { recordClipViewBestEffort } from "@/lib/clip-view-tracking"
import { exitFullscreenBestEffort } from "@/lib/fullscreen"
import { userAvatar } from "@/lib/user-display"
import { DialogClose, DialogViewportContent } from "@/ui/components/dialog"
import { GameIcon } from "@/ui/components/game-icon"
import { useMediaQuery } from "@/ui/hooks/use-media-query"
import { XIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  clipBrowserDownloadActionSupported,
  startClipDownload,
} from "./clip-download-button"
import { ClipMentionsRow } from "./clip-mentions-row"
import { ClipTitleWithVisibility, ClipVisibilityBadge } from "./clip-meta"
import { ClipPlayer } from "./clip-player"
import { ClipTagsRow } from "./clip-tags-row"
import { ClipAuthorLink, MobileActionsRail } from "./clip-viewer-mobile-actions"
import { renderHashtagTokens } from "./description-tokens"
import { useClipAccess } from "./use-clip-access"
import { useClipRetry } from "./use-clip-retry"
import { useClipShare } from "./use-clip-share"
import { useClipViewerDelete } from "./use-clip-viewer-delete"
import { useVerticalPaging } from "./use-vertical-paging"

const MOBILE_SWIPE_HINT_SEEN_KEY = "alloy.mobileClipSwipeHintSeen"
/** Videos keep the 16:9 frame the desktop viewer uses. */
const VIDEO_ASPECT_RATIO = 16 / 9
/** Hides landscape overlays while the player hides its own controls. */
const FADE_WITH_PLAYER_CHROME = cn(
  "transition-opacity duration-300",
  "group-has-[[data-chrome=hidden]]/viewer:pointer-events-none group-has-[[data-chrome=hidden]]/viewer:opacity-0",
)

interface MobileClipViewerBodyProps {
  row: ClipRow
  onDeleted?: () => void
  prev?: ClipRow | null
  next?: ClipRow | null
  onNavigate: (entry: ClipRow) => void
}

function MobileClipViewerBody(props: MobileClipViewerBodyProps) {
  const access = useClipAccess(() => props.row.authorId)

  /* ---- derived ---- */
  const handle = () => props.row.authorUsername
  const avatar = () =>
    userAvatar({
      id: props.row.authorId,
      username: props.row.authorUsername,
      image: props.row.authorImage,
    })
  const avatarStyle = () => ({ background: avatar().bg, color: avatar().fg })

  const share = useClipShare(() => ({
    clipId: props.row.id,
    gameSlug: props.row.gameRef?.slug ?? null,
    title: props.row.title,
    privacy: props.row.privacy,
  }))

  /* ---- edit / delete ---- */
  const navigate = useNavigate()
  const deleteFlow = useClipViewerDelete({
    row: () => props.row,
    onDeleted: () => props.onDeleted?.(),
  })
  const retry = useClipRetry(() => props.row)

  /* ---- swipe hint ---- */
  const [showSwipeHint, setShowSwipeHint] = createSignal(false)

  createEffect(
    () => Boolean(props.prev || props.next),
    (hasNeighbours) => {
      if (!hasNeighbours) return
      if (readSessionStorageItem(MOBILE_SWIPE_HINT_SEEN_KEY) === "true") return
      writeSessionStorageItem(MOBILE_SWIPE_HINT_SEEN_KEY, "true")
      setShowSwipeHint(true)
    },
  )

  // Hiding keys off the hint itself: a re-run of the effect above (new
  // neighbours) takes the "seen" early return and would otherwise cancel the
  // only timer that hides it.
  createEffect(showSwipeHint, (shown) => {
    if (!shown) return
    const timer = window.setTimeout(() => setShowSwipeHint(false), 2400)
    return () => window.clearTimeout(timer)
  })

  /* ---- swipe gesture ---- */
  const paging = useVerticalPaging({
    prev: () => props.prev ?? null,
    next: () => props.next ?? null,
    onPage: (entry) => props.onNavigate(entry),
    pageKey: () => props.row.id,
  })

  let initialFocus: HTMLDivElement | undefined

  const isLandscape = useMediaQuery("(orientation: landscape)")

  onSettled(() => () => {
    exitFullscreenBestEffort("mobile clip viewer cleanup")
  })

  const [reannouncePending, setReannouncePending] = createSignal(false)
  const reannounce = () => {
    const clipId = props.row.id
    setReannouncePending(true)
    // `reannounceClip` toasts both outcomes, and this component outlives the
    // sheet that closes on tap.
    void reannounceClip(clipId).finally(() => setReannouncePending(false))
  }

  return (
    <>
      <DialogViewportContent
        initialFocus={() => initialFocus ?? null}
        class="h-dvh w-dvw rounded-none border-0 shadow-none"
      >
        {/* A black page whatever the theme, like other phone video viewers.
            The forced `dark` subtree keeps the details, tags and mentions on
            the dark theme's colours, readable against it. */}
        <div
          ref={paging.viewerRef}
          data-slot="mobile-clip-viewer"
          data-orientation={isLandscape() ? "landscape" : "portrait"}
          class="group/viewer dark relative h-full touch-none overflow-hidden bg-black"
        >
          {/* ---- Page track: neighbours wait above and below the clip ---- */}
          <div ref={paging.trackRef} class="absolute inset-0">
            <Show when={props.prev}>
              {(row) => (
                <NeighbourPage
                  row={row()}
                  isLandscape={isLandscape()}
                  class="-translate-y-full"
                />
              )}
            </Show>

            <ClipPage
              row={props.row}
              isLandscape={isLandscape()}
              media={
                <div
                  ref={(element) => (initialFocus = element)}
                  tabindex={-1}
                  class="w-full outline-none"
                >
                  <ClipPlayer
                    clipId={props.row.id}
                    aspectRatio={clipPageAspectRatio(props.row)}
                    playbackContentType={props.row.playbackContentType}
                    sourceCodecs={props.row.sourceCodecs}
                    sourceVersion={props.row.sourceVersion}
                    renditions={props.row.renditions}
                    durationMs={props.row.durationMs}
                    thumbnail={clipThumbnail(props.row)}
                    thumbnailBlurHash={props.row.thumbBlurHash}
                    fallbackSeed={props.row.gameId ?? props.row.id}
                    status={props.row.status}
                    encodeProgress={props.row.encodeProgress}
                    encodeStage={props.row.encodeStage}
                    encodeTier={props.row.encodeTier}
                    encodeTierIndex={props.row.encodeTierIndex}
                    encodeTierCount={props.row.encodeTierCount}
                    failureReason={props.row.failureReason}
                    canRetry={retry.canRetry()}
                    onRetry={retry.onRetry}
                    retryPending={retry.retryPending()}
                    maxDisplayHeight="100cqh"
                    chromeSize="compact"
                    onPlayThreshold={() =>
                      recordClipViewBestEffort(props.row.id)
                    }
                    autoPlay
                    enableHorizontalSeekShortcuts={false}
                    class={cn(
                      // Letterboxing inside the frame is black, as on desktop.
                      "bg-black data-[fullscreen=true]:rounded-none",
                      // Portrait fills the full width, so the player sits
                      // flush against the screen edges; rounded corners would
                      // float off them. Only round when landscape centers it
                      // with side margins.
                      isLandscape() ? "rounded-lg" : "rounded-none",
                    )}
                  />
                </div>
              }
            />

            <Show when={props.next}>
              {(row) => (
                <NeighbourPage
                  row={row()}
                  isLandscape={isLandscape()}
                  class="translate-y-full"
                />
              )}
            </Show>
          </div>

          {/* ---- Landscape metadata overlay ---- */}
          <Show when={isLandscape()}>
            <div
              class={cn(
                "pointer-events-none absolute inset-x-0 top-0 z-20 flex items-center gap-3 bg-gradient-to-b from-black/70 via-black/35 to-transparent pt-[max(0.75rem,calc(env(safe-area-inset-top)+0.25rem))] pr-[calc(max(0.75rem,calc(env(safe-area-inset-right)+0.25rem))+3rem)] pb-10 pl-[max(0.75rem,calc(env(safe-area-inset-left)+0.25rem))]",
                FADE_WITH_PLAYER_CHROME,
              )}
            >
              <ClipAuthorLink
                handle={handle()}
                avatar={avatar()}
                avatarStyle={avatarStyle()}
                author={handle()}
                size="md"
                class="pointer-events-auto inline-flex shrink-0 items-center gap-2"
                textClassName="text-base font-semibold text-white"
              />
              <div class="flex min-w-0 flex-1 items-center gap-2">
                <h2 class="line-clamp-1 min-w-0 text-base font-semibold text-white/90">
                  {props.row.title}
                </h2>
                <Show when={props.row.privacy !== "public"}>
                  <ClipVisibilityBadge
                    privacy={props.row.privacy}
                    class="bg-white/10 text-white/75"
                  />
                </Show>
              </div>
            </div>
          </Show>

          {/* ---- Action rail: stays put while pages slide past ---- */}
          <div
            class={cn(
              "absolute z-20 flex flex-col items-center drop-shadow-[0_1px_3px_rgba(0,0,0,0.65)]",
              isLandscape()
                ? cn(
                    "right-[max(0.75rem,calc(env(safe-area-inset-right)+0.25rem))] bottom-[max(3.5rem,calc(env(safe-area-inset-bottom)+1rem))] w-9 gap-4",
                    FADE_WITH_PLAYER_CHROME,
                  )
                : "right-[max(0.75rem,calc(env(safe-area-inset-right)+0.25rem))] bottom-[max(1.25rem,env(safe-area-inset-bottom))] gap-5",
            )}
          >
            <MobileActionsRail
              clipTitle={props.row.title}
              canManage={access.canManage()}
              deleting={deleteFlow.pending()}
              canDownload={clipBrowserDownloadActionSupported(props.row)}
              reannounce={
                access.isAdmin() &&
                props.row.status === "ready" &&
                props.row.privacy === "public"
                  ? {
                      disabled: props.row.encodeActive || reannouncePending(),
                      onReannounce: reannounce,
                    }
                  : null
              }
              shareState={share.feedback().state}
              shareError={(() => {
                const feedback = share.feedback()
                return feedback.state === "error" ? feedback.message : null
              })()}
              shareDisabled={props.row.privacy === "private"}
              iconSizeClassName={isLandscape() ? "size-6" : "size-7"}
              onShare={() => void share.share()}
              onDownload={() => startClipDownload(props.row.id)}
              onEdit={() => {
                // The edit view lives at its own route; navigating there drops the
                // `clip` search param and closes this viewer.
                navigate(`/library/clips/${props.row.id}`)
              }}
              onDelete={deleteFlow.openDialog}
            />
          </div>

          {/* ---- Close button ---- */}
          <DialogClose
            class={cn(
              "inline-flex size-9 items-center justify-center rounded-full",
              "text-white/85 transition-colors hover:text-white",
              "focus-visible:ring-2 focus-visible:ring-white/40 focus-visible:ring-offset-0 focus-visible:outline-none",
              "[&_svg]:pointer-events-none [&_svg]:size-5 [&_svg]:shrink-0",
              "absolute top-[max(0.75rem,calc(env(safe-area-inset-top)+0.25rem))] right-[max(0.75rem,calc(env(safe-area-inset-right)+0.25rem))] z-30",
              isLandscape() && FADE_WITH_PLAYER_CHROME,
            )}
            aria-label={t("Close")}
          >
            <XIcon />
          </DialogClose>

          <Show when={showSwipeHint() && !isLandscape()}>
            <div
              aria-hidden="true"
              class={cn(
                "border-border bg-surface-raised pointer-events-none absolute inset-x-0 top-[max(1rem,calc(env(safe-area-inset-top)+0.5rem))] z-30 mx-auto w-fit rounded-full border px-3 py-1.5",
                "text-foreground-muted text-xs font-semibold tracking-wide shadow-md",
                "animate-in animation-duration-200 fade-in-0 slide-in-from-top-1",
              )}
            >
              {t("Swipe to navigate")}
            </div>
          </Show>
        </div>
      </DialogViewportContent>

      <DeleteClipDialog
        open={deleteFlow.open()}
        onOpenChange={deleteFlow.setOpen}
        pending={deleteFlow.pending()}
        error={deleteFlow.error()}
        title={props.row.title}
        onConfirm={deleteFlow.confirm}
      />
    </>
  )
}

function clipThumbnail(row: ClipRow): string | null {
  return row.thumbKey ? clipThumbnailUrl(row.id, row.thumbVersion) : null
}

function clipPageAspectRatio(row: ClipRow): number {
  return row.mediaKind === "image" && row.width && row.height
    ? row.width / row.height
    : VIDEO_ASPECT_RATIO
}

/**
 * One page of the viewer: the media centred in the space above the clip's
 * details; landscape leaves the whole screen to the media. A neighbour page
 * shares this layout, so the clip that slides in lands exactly where the
 * player then takes over.
 */
function ClipPage(props: {
  row: ClipRow
  isLandscape: boolean
  media: JSX.Element
  class?: string
  inert?: boolean
}) {
  return (
    <div
      class={cn("absolute inset-0 flex flex-col", props.class)}
      inert={props.inert}
      aria-hidden={props.inert ? "true" : undefined}
    >
      <div class="[container-type:size] flex min-h-0 flex-1 items-center justify-center">
        {props.media}
      </div>
      <Show when={!props.isLandscape}>
        <ClipPageDetails row={props.row} />
      </Show>
    </div>
  )
}

/** A neighbouring clip's poster and details, shown while a swipe pulls it in. */
function NeighbourPage(props: {
  row: ClipRow
  isLandscape: boolean
  class: string
}) {
  const frameStyle = (): JSX.CSSProperties => {
    const ratio = clipPageAspectRatio(props.row)
    return {
      "aspect-ratio": String(ratio),
      width: `min(100%, calc(100cqh * ${ratio}))`,
      "max-height": "100cqh",
    }
  }
  return (
    <ClipPage
      row={props.row}
      isLandscape={props.isLandscape}
      class={props.class}
      inert
      media={
        <Show
          when={clipThumbnail(props.row)}
          fallback={<div class="bg-black" style={frameStyle()} />}
        >
          {(thumbnail) => (
            <img
              src={thumbnail()}
              alt=""
              class={cn(
                "bg-black object-contain",
                props.isLandscape ? "rounded-lg" : "rounded-none",
              )}
              style={frameStyle()}
              decoding="async"
            />
          )}
        </Show>
      }
    />
  )
}

/** Game, author, title and the rest, bottom-left beside the action rail. */
function ClipPageDetails(props: { row: ClipRow }) {
  const gameLabel = () => clipGameLabel(props.row)
  const gameIcon = () =>
    props.row.gameRef?.iconUrl ?? props.row.gameRef?.logoUrl ?? null
  const avatar = () =>
    userAvatar({
      id: props.row.authorId,
      username: props.row.authorUsername,
      image: props.row.authorImage,
    })
  const avatarStyle = () => ({ background: avatar().bg, color: avatar().fg })

  return (
    <div
      class={cn(
        "relative z-10 flex max-h-[min(40dvh,16rem)] min-h-0 shrink-0 flex-col justify-end gap-2.5 overflow-hidden pt-4",
        // Room for the action rail, which sits outside the sliding page.
        "pr-[calc(max(0.75rem,calc(env(safe-area-inset-right)+0.25rem))+2.75rem)] pb-[max(1.25rem,env(safe-area-inset-bottom))] pl-[max(0.75rem,calc(env(safe-area-inset-left)+0.25rem))]",
      )}
    >
      <Show
        when={props.row.gameRef}
        fallback={
          <span class="text-foreground text-base font-semibold">
            {gameLabel()}
          </span>
        }
      >
        {(gameRef) => (
          <a
            href={gameHref(gameRef().slug)}
            class="inline-flex w-fit items-center gap-2"
          >
            <GameIcon
              src={gameIcon()}
              name={gameLabel()}
              class="size-6 rounded"
            />
            <span class="text-foreground text-base font-semibold">
              {gameLabel()}
            </span>
          </a>
        )}
      </Show>

      <ClipAuthorLink
        handle={props.row.authorUsername}
        avatar={avatar()}
        avatarStyle={avatarStyle()}
        author={props.row.authorUsername}
        size="md"
        class="inline-flex w-fit items-center gap-2"
        textClassName="text-foreground text-lg font-bold"
      />

      <ClipTitleWithVisibility
        title={props.row.title}
        privacy={props.row.privacy}
        titleClassName="text-foreground line-clamp-2 min-w-0 text-base leading-tight font-semibold"
      />

      <ClipMentionsRow mentions={props.row.mentions ?? []} />

      <Show when={props.row.description}>
        {(description) => (
          <p class="text-foreground-muted line-clamp-3 text-sm leading-relaxed whitespace-pre-wrap">
            {renderHashtagTokens(description())}
          </p>
        )}
      </Show>

      <ClipTagsRow tags={props.row.tags} />
    </div>
  )
}

export { MobileClipViewerBody }
