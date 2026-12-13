import { revalidate, useNavigate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, Errored, For, Loading, Show } from "solid-js"

import { isApiError } from "@/api/client"
import { ContentEmptyState } from "@/components/feedback/empty-state"
import { t } from "@/i18n"
import { clipHref } from "@/lib/app-paths"
import { clipGameLabel } from "@/lib/clip-format"
import type { ClipRow } from "@/lib/clip-queries"
import { formatRelativeTime } from "@/lib/date-format"
import { getMoreClips } from "@/lib/feed-queries"
import { formatCount } from "@/lib/number-format"
import { currentSession } from "@/lib/session"
import { userAvatar } from "@/lib/user-display"
import { Button } from "@/ui/components/button"
import { Spinner } from "@/ui/components/spinner"

import { ClipCardTrigger } from "./clip-card-trigger"
import {
  clipBrowserDownloadActionSupported,
  ClipBrowserDownloadMenuItem,
} from "./clip-download-button"
import { ClipListProvider } from "./clip-list-context"
import { ClipMeta } from "./clip-meta"

export function ClipDetailsPanel(props: {
  row: ClipRow
  onRequestDelete: () => void
  deletePending: boolean
  onNavigate: (row: ClipRow) => void
  /** Viewer dialog close button, level with the title. */
  closeAction?: JSX.Element
  /**
   * The player or image. It fills the left column and sets the sheet's
   * height; the clip's panel runs beside it.
   */
  media: JSX.Element
}) {
  const navigate = useNavigate()
  const viewerId = () => currentSession()?.user.id ?? null
  const isScreenshot = () => props.row.mediaKind === "image"
  const moreLabel = () =>
    isScreenshot() ? t("More screenshots") : t("More clips")

  const retryMoreClips = (reset: () => void) => {
    revalidate(
      getMoreClips.keyFor(
        props.row.id,
        props.row.gameId,
        props.row.mediaKind,
        viewerId(),
      ),
    )
    reset()
  }

  return (
    <div class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,1fr)_var(--clip-modal-sidebar)] lg:grid-rows-[minmax(0,1fr)]">
      <div class="min-w-0 self-center">{props.media}</div>
      {/* The clip's panel: its details, then "More clips", scrolling as one.
          Size containment keeps the panel from setting the sheet's height:
          the media decides it. */}
      <aside class="border-border flex min-h-0 [scrollbar-width:thin] [scrollbar-color:var(--border-strong)_transparent] flex-col overflow-y-auto overscroll-contain border-l max-lg:border-t max-lg:border-l-0 lg:[contain:size]">
        <div class="border-border border-b px-5 pt-4 pb-5">
          <ClipMeta
            clipId={props.row.id}
            status={props.row.status}
            encodeActive={props.row.encodeActive}
            authorId={props.row.authorId}
            title={props.row.title}
            game={clipGameLabel(props.row)}
            gameRef={props.row.gameRef}
            views={formatCount(props.row.viewCount)}
            viewCount={props.row.viewCount}
            postedAt={formatRelativeTime(
              props.row.publishedAt ?? props.row.createdAt,
            )}
            privacy={props.row.privacy}
            description={props.row.description}
            mentions={props.row.mentions ?? []}
            tags={props.row.tags}
            uploader={{
              handle: props.row.authorUsername,
              name: props.row.authorUsername,
              avatar: userAvatar({
                id: props.row.authorId,
                username: props.row.authorUsername,
                image: props.row.authorImage,
              }),
            }}
            canDownload={clipBrowserDownloadActionSupported(props.row)}
            downloadAction={<ClipBrowserDownloadMenuItem row={props.row} />}
            onEdit={() => navigate(`/library/clips/${props.row.id}`)}
            closeAction={props.closeAction}
            onRequestDelete={props.onRequestDelete}
            deletePending={props.deletePending}
          />
        </div>
        <section aria-label={moreLabel()} class="flex flex-col">
          <h2 class="text-foreground px-5 pt-4 pb-3 text-[15px] leading-6 font-semibold">
            {moreLabel()}
          </h2>
          <div class="flex flex-col gap-4 px-5 pb-5">
            <Errored
              fallback={moreClipsErrorView(
                () => clipHref(props.row.gameRef?.slug ?? null, props.row.id),
                isScreenshot,
                retryMoreClips,
              )}
            >
              <Loading
                fallback={
                  <div role="status" aria-label={t("Loading")}>
                    <Spinner class="size-5" />
                  </div>
                }
              >
                <MoreClips
                  clipId={props.row.id}
                  gameId={props.row.gameId}
                  mediaKind={props.row.mediaKind}
                  viewerId={viewerId()}
                  onOpen={props.onNavigate}
                />
              </Loading>
            </Errored>
          </div>
        </section>
      </aside>
    </div>
  )
}

/**
 * The "More clips" `<Errored>` fallback: signed-out viewers on a browse-gated
 * instance get a sign-in link back to the clip, other failures a retry.
 */
function moreClipsErrorView(
  clipPath: () => string,
  isScreenshot: () => boolean,
  retry: (reset: () => void) => void,
) {
  return (error: () => unknown, reset: () => void) => (
    <Show
      when={isUnauthorized(error())}
      fallback={
        <div class="text-foreground-muted text-sm" role="status">
          <p>
            {isScreenshot()
              ? t("Couldn't load more screenshots")
              : t("Couldn't load more clips")}
          </p>
          <Button variant="ghost" size="sm" onClick={() => retry(reset)}>
            {t("Retry")}
          </Button>
        </div>
      }
    >
      <a
        href={`/login?${new URLSearchParams({ redirect: clipPath() }).toString()}`}
        class="text-accent text-sm hover:underline"
      >
        {isScreenshot()
          ? t("Sign in to see more screenshots")
          : t("Sign in to see more clips")}
      </a>
    </Show>
  )
}

function isUnauthorized(error: unknown): boolean {
  return isApiError(error) && error.status === 401
}

function MoreClips(props: {
  clipId: string
  gameId: string | null
  mediaKind: ClipRow["mediaKind"]
  viewerId: string | null
  onOpen: (row: ClipRow) => void
}) {
  const moreClips = createMemo(() =>
    getMoreClips(props.clipId, props.gameId, props.mediaKind, props.viewerId),
  )
  const rows = () => moreClips().items
  return (
    <Show
      when={rows().length > 0}
      fallback={
        <ContentEmptyState
          seed={`more-clips-${props.clipId}-empty`}
          size="sm"
          title={
            props.mediaKind === "image"
              ? t("No other screenshots yet")
              : t("No other clips yet")
          }
        />
      }
    >
      <ClipListProvider rows={rows()}>
        <For each={rows()} keyed={(row) => row.id}>
          {(row) => (
            <ClipCardTrigger
              row={row()}
              metaVariant="compact"
              onOpen={props.onOpen}
            />
          )}
        </For>
      </ClipListProvider>
    </Show>
  )
}
