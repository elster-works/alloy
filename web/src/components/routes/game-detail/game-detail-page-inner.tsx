import { useNavigate } from "@solidjs/router"
import { createMemo, Loading, Show } from "solid-js"

import type { MediaFilter } from "@/api/schema.gen"
import {
  FilterChipRail,
  type FilterChipOption,
} from "@/components/clip/filter-chip-rail"
import {
  MediaFilterControl,
  SortDropdown,
} from "@/components/clip/toolbar-controls"
import { FeedSection } from "@/components/routes/home/feed-section"
import { t } from "@/i18n"
import { gameHref } from "@/lib/app-paths"
import { feedFilterId } from "@/lib/feed-queries"
import { DEFAULT_CLIP_SORT, CLIP_SORT_OPTIONS } from "@/lib/feed-search"
import { getGame, getGameCreators } from "@/lib/game-queries"
import type { GameSearch } from "@/lib/game-search"
import { usePageTitle } from "@/lib/page-title"
import { searchHref } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { userChipData } from "@/lib/user-display"
import { AppMain } from "@/ui/components/app-shell"
import { PersonAvatar } from "@/ui/components/avatar"
import { PageToolbar } from "@/ui/components/page-toolbar"

import { GameHeader } from "./game-header"
import { gameFeedFilter } from "./game-page-search"

/**
 * The game's creators, or null when they could not be loaded: the rail and
 * the toolbar treat a failure like "not known yet" instead of failing the
 * page.
 */
function readCreators(slug: string, media: MediaFilter) {
  return getGameCreators(slug, media).catch(() => null)
}

/**
 * A game's page. Reads the game itself: wrap it in `<Loading>` and an
 * `<Errored>` (the route module does, with the not-found state).
 */
export function GameDetailPageInner(props: {
  gameId: string
  search: GameSearch
}) {
  const navigate = useNavigate()
  const href = (changes: Partial<GameSearch>) => {
    const { sort, creator, media } = { ...props.search, ...changes }
    return searchHref(gameHref(props.gameId), {
      sort: sort === DEFAULT_CLIP_SORT ? undefined : sort,
      creator,
      media: media === "all" ? undefined : media,
    })
  }

  const game = createMemo(() => getGame(props.gameId))
  usePageTitle(() => game().name)
  // The search changes with every query-string change (`?clip=` when the
  // viewer opens); the filter keeps its identity while its contents match,
  // so the list keeps the pages it has loaded.
  const filter = createMemo(() => gameFeedFilter(props.gameId, props.search), {
    equals: (a, b) => feedFilterId(a) === feedFilterId(b),
  })
  // Creators across every media kind: when there are none the game has no
  // public posts at all, so there's nothing for the toolbar to filter.
  const allCreators = createMemo(() => readCreators(props.gameId, "all"))
  const showToolbar = () => allCreators()?.items.length !== 0

  const toolbar = () => (
    <PageToolbar rail={false}>
      <Loading fallback={null}>
        <GameCreatorChips
          gameId={props.gameId}
          creator={props.search.creator}
          media={props.search.media}
          href={(creator) => href({ creator })}
        />
      </Loading>
      <div class="ml-auto flex shrink-0 items-center gap-2">
        <MediaFilterControl
          value={props.search.media}
          onChange={(media) => navigate(href({ media }))}
        />
        <SortDropdown
          value={props.search.sort}
          options={CLIP_SORT_OPTIONS}
          contentClassName="w-40"
          href={(sort) => href({ sort })}
        />
      </div>
    </PageToolbar>
  )

  return (
    <AppMain class="!px-0 !pt-0">
      <div class="flex w-full flex-col">
        <GameHeader game={game()} />
        <div class="flex flex-col px-[var(--app-content-padding)]">
          {/* Until the creators arrive the toolbar shows. */}
          <Loading fallback={toolbar()}>
            <Show when={showToolbar()}>{toolbar()}</Show>
          </Loading>
          <FeedSection
            filter={filter()}
            sort={props.search.sort}
            viewerId={currentUser()?.id}
          />
        </div>
      </div>
    </AppMain>
  )
}

/**
 * Creator chips — the game page's counterpart of the home feed's game chips:
 * narrows the game's feed to a single author. Hidden until the creators list
 * arrives (or when the game has no public clips).
 */
function GameCreatorChips(props: {
  gameId: string
  href: (creator: string | null) => string
  creator: string | null
  media: MediaFilter
}) {
  const creators = createMemo(
    async () => (await readCreators(props.gameId, props.media))?.items ?? [],
  )

  const options = createMemo<FilterChipOption[]>(() => [
    { key: null, label: t("All users") },
    ...creators().map((row) => {
      const chip = userChipData(row)
      return {
        key: row.id,
        label: chip.name,
        renderIcon: () => <PersonAvatar size="sm" avatar={chip.avatar} />,
      }
    }),
  ])

  return (
    <Show when={creators().length > 0}>
      <FilterChipRail
        options={options()}
        activeKey={props.creator}
        href={props.href}
      />
    </Show>
  )
}
