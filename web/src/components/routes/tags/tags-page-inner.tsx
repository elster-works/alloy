import { createMemo, Errored, Loading, Match, Show, Switch } from "solid-js"

import type { GameListItem } from "@/api/schema.gen"
import { ClipCardList } from "@/components/clip/clip-card-list"
import {
  SortDropdown,
  type SortDropdownOption,
} from "@/components/clip/toolbar-controls"
import { EmptyState } from "@/components/feedback/empty-state"
import { ListFooter } from "@/components/feedback/list-footer"
import { GameFilterRail } from "@/components/routes/game-filter-rail"
import { LoadErrorState } from "@/components/routes/load-error"
import { t, tp } from "@/i18n"
import { createClipList } from "@/lib/clip-queries"
import { sanitizeTag } from "@/lib/contracts"
import { parseFeedSearch, type FeedSearch } from "@/lib/feed-search"
import { formatCount } from "@/lib/number-format"
import { searchHref, useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import {
  getTagClipsPage,
  getTagSummary,
  type TagClipsFilters,
} from "@/lib/tag-queries"
import { AppMain } from "@/ui/components/app-shell"
import { LoadingState } from "@/ui/components/loading-state"
import { PageToolbar } from "@/ui/components/page-toolbar"
import { HashIcon, TagIcon } from "@/ui/icons"

import { tagFilters } from "./tag-page-search"

const SORTS: ReadonlyArray<SortDropdownOption<"top" | "recent">> = [
  { key: "top", label: t("Top") },
  { key: "recent", label: t("Recent") },
]

export function TagsPageInner(props: { tag: string }) {
  const viewerId = () => currentUser()?.id
  const search = useRouteSearch(parseFeedSearch)
  const tag = () => sanitizeTag(props.tag)
  // The search changes with every query-string change (`?clip=` when the
  // viewer opens); the filters keep their identity while their values
  // match, so the list keeps the pages it has loaded.
  const filters = createMemo(() => tagFilters(search()), {
    equals: (a, b) => a.sort === b.sort && a.gameId === b.gameId,
  })
  // A failed summary only costs the header count and the game rail.
  const summary = createMemo(() =>
    getTagSummary(tag()).catch(() => ({ clipCount: null, items: [] })),
  )

  return (
    <AppMain>
      <div class="flex w-full flex-col">
        <Loading
          fallback={
            <>
              <TagHeader tag={tag()} clipCount={undefined} />
              <PageToolbar rail={false}>
                <TagFilterBar tag={tag()} search={search()} games={[]} />
              </PageToolbar>
            </>
          }
        >
          <TagHeader tag={tag()} clipCount={summary().clipCount} />
          <PageToolbar rail={false}>
            <TagFilterBar
              tag={tag()}
              search={search()}
              games={summary().items}
            />
          </PageToolbar>
        </Loading>

        <TagClipsSection
          tag={tag()}
          filters={filters()}
          viewerId={viewerId()}
        />
      </div>
    </AppMain>
  )
}

function clipCountLabel(count: number) {
  return t("{count} {label}", {
    count: formatCount(count),
    label: tp(count, "clip", "clips"),
  })
}

function TagHeader(props: {
  tag: string
  /** `undefined` while loading; `null` when it could not be loaded. */
  clipCount: number | null | undefined
}) {
  return (
    <header class="mb-1 flex min-w-0 items-center gap-3 py-2 sm:gap-4 sm:py-3">
      <span class="border-border bg-surface-raised text-foreground-muted grid size-10 shrink-0 place-items-center rounded-lg border sm:size-12">
        <HashIcon class="size-5 sm:size-6" />
      </span>
      <div class="min-w-0">
        <h1 class="text-foreground text-xl leading-tight font-semibold tracking-[-0.02em] [overflow-wrap:anywhere] sm:text-2xl">
          {props.tag}
        </h1>
        <Switch>
          <Match when={props.clipCount === undefined}>
            <span
              aria-hidden="true"
              class="bg-surface-raised mt-1 block h-4 w-16 animate-pulse rounded"
            />
          </Match>
          <Match when={props.clipCount}>
            {(count) => (
              <p class="text-foreground-muted mt-0.5 text-sm font-medium tabular-nums">
                {clipCountLabel(count())}
              </p>
            )}
          </Match>
          <Match when={props.clipCount === 0}>
            <p class="text-foreground-muted mt-0.5 text-sm font-medium tabular-nums">
              {clipCountLabel(0)}
            </p>
          </Match>
        </Switch>
      </div>
    </header>
  )
}

function TagFilterBar(props: {
  tag: string
  search: FeedSearch
  games: readonly GameListItem[]
}) {
  const path = () => `/tags/${encodeURIComponent(props.tag)}`

  return (
    <>
      <Show when={props.games.length > 0}>
        <GameFilterRail
          games={props.games}
          gameKey={(game) => game.id}
          activeGame={props.search.game ?? null}
          href={(game) => searchHref(path(), { sort: props.search.sort, game })}
        />
      </Show>

      <div class="shrink-0">
        <SortDropdown
          value={props.search.sort ?? "top"}
          options={SORTS}
          contentClassName="w-40"
          href={(sort) =>
            searchHref(path(), {
              sort: sort === "top" ? undefined : sort,
              game: props.search.game,
            })
          }
        />
      </div>
    </>
  )
}

type TagClipsSectionProps = {
  tag: string
  filters: TagClipsFilters
  viewerId: string | undefined
}

/** The `<Errored>` fallback; kept outside the component so it isn't remade. */
function clipsLoadError(_error: () => unknown, reset: () => void) {
  return (
    <LoadErrorState title={t("Couldn't load clips")} onRetry={() => reset()} />
  )
}

function TagClipsSection(props: TagClipsSectionProps) {
  return (
    <Errored fallback={clipsLoadError}>
      <Loading fallback={<LoadingState />}>
        <TagClipsList
          tag={props.tag}
          filters={props.filters}
          viewerId={props.viewerId}
        />
      </Loading>
    </Errored>
  )
}

function TagClipsList(props: TagClipsSectionProps) {
  const list = createClipList((cursor) =>
    getTagClipsPage(props.tag, props.filters, cursor),
  )
  return (
    <Show
      when={list.items().length > 0 || list.hasMore()}
      fallback={
        <EmptyState
          icon={TagIcon}
          size="lg"
          title={t("No clips tagged #{tag}", { tag: props.tag })}
          hint={
            props.filters.gameId
              ? t("Try a different game or clear the filter.")
              : t("Try a different hashtag.")
          }
        />
      }
    >
      <section
        aria-busy={list.refreshing() ? "true" : undefined}
        class={list.refreshing() ? "opacity-70 transition-opacity" : undefined}
      >
        <ClipCardList
          rows={list.items()}
          isOwnedByViewer={(row) => row.authorId === props.viewerId}
          more={list}
        />
        <ListFooter
          list={list}
          auto
          errorTitle={t("Couldn't load more clips")}
        />
      </section>
    </Show>
  )
}
