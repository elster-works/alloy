import { createDeferred, Errored, Loading, Show, type Accessor } from "solid-js"

import type { FeedSort } from "@/api/schema.gen"
import { ClipCardList } from "@/components/clip/clip-card-list"
import { ContentEmptyState } from "@/components/feedback/empty-state"
import { ListFooter } from "@/components/feedback/list-footer"
import { LoadErrorState } from "@/components/routes/load-error"
import { t } from "@/i18n"
import {
  createFeedList,
  feedFilterId,
  getFeedPage,
  type FeedFilter,
} from "@/lib/feed-queries"
import { LoadingState } from "@/ui/components/loading-state"
import { cn } from "@/ui/lib/utils"

import { FEED_PAGE_LIMIT } from "./home-feed"

type FeedSectionProps = {
  filter: FeedFilter
  sort: FeedSort
  viewerId: string | undefined
}

function emptyTitle(filter: FeedFilter): string {
  if (filter.media === "image") return t("No screenshots yet")
  if (filter.media === "all") return t("No posts yet")
  switch (filter.kind) {
    case "all":
      return t("No public clips yet")
    case "game":
      return t("No clips in this game yet")
  }
}

/**
 * True once the feed has loaded and holds no rows. Reads the same `query` as
 * FeedSection, so callers can hide filter chrome over an empty feed. Never
 * suspends: false while the first page loads or when it failed (the feed
 * shows the error).
 */
export function useIsFeedEmpty(
  filter: Accessor<FeedFilter>,
  sort: Accessor<FeedSort>,
): Accessor<boolean> {
  return createDeferred(
    async () => {
      try {
        const page = await getFeedPage(filter(), sort(), null, FEED_PAGE_LIMIT)
        return page.items.length === 0
      } catch {
        return false
      }
    },
    { loadingValue: false },
  )
}

function FeedSectionBody(props: FeedSectionProps) {
  const feedId = () => `${feedFilterId(props.filter)}:${props.sort}`
  const list = createFeedList(() => ({
    filter: props.filter,
    sort: props.sort,
    limit: FEED_PAGE_LIMIT,
  }))
  const hasRows = () => list.items().length > 0
  const isRefreshing = () => hasRows() && list.refreshing()
  return (
    <section aria-busy={isRefreshing() ? "true" : undefined}>
      <div
        class={cn(
          "transition-opacity duration-150",
          isRefreshing() && "opacity-70",
        )}
      >
        <Show
          when={hasRows() || list.hasMore()}
          fallback={
            <ContentEmptyState
              seed={`feed-${feedId()}-empty`}
              size="lg"
              title={emptyTitle(props.filter)}
              hint={t("Be the first to post one.")}
            />
          }
        >
          <ClipCardList
            rows={list.items()}
            isOwnedByViewer={(row) => row.authorId === props.viewerId}
            hide={props.filter.kind === "game" ? "game" : undefined}
            more={list}
          />
        </Show>
      </div>

      <ListFooter list={list} auto errorTitle={t("Couldn't load more clips")} />
    </section>
  )
}

function feedLoadError(_error: unknown, reset: () => void) {
  return (
    <section>
      <LoadErrorState title={t("Couldn't load feed")} onRetry={reset} />
    </section>
  )
}

export function FeedSection(props: FeedSectionProps) {
  return (
    <Errored fallback={feedLoadError}>
      <Loading
        fallback={
          <section>
            <LoadingState />
          </section>
        }
      >
        <FeedSectionBody
          filter={props.filter}
          sort={props.sort}
          viewerId={props.viewerId}
        />
      </Loading>
    </Errored>
  )
}
