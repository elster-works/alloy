import { useNavigate } from "@solidjs/router"
import { createMemo, Loading, Show } from "solid-js"

import type { FeedSort, MediaFilter } from "@/api/schema.gen"
import {
  FilterChipRail,
  type FilterChipOption,
} from "@/components/clip/filter-chip-rail"
import { MediaFilterControl } from "@/components/clip/media-filter-control"
import { SortDropdown } from "@/components/clip/sort-dropdown"
import { FeedSection } from "@/components/routes/home/feed-section"
import { t } from "@/i18n"
import { CLIP_SORT_OPTIONS } from "@/lib/clip-sort"
import { feedFilterId } from "@/lib/feed-queries"
import { getGame, getGameCreators } from "@/lib/game-queries"
import { parseGameSearch } from "@/lib/game-search"
import { useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { userChipData } from "@/lib/user-display"
import { AppMain } from "@/ui/components/app-shell"
import { Avatar, AvatarFallback, AvatarImage } from "@/ui/components/avatar"
import { PageToolbar } from "@/ui/components/page-toolbar"

import { GameHeader } from "./game-header"
import {
  gameFeedFilter,
  gamePageHref,
  gamePageSearch,
} from "./game-page-search"

const ALL_CREATORS = "__all"

type GameDetailPageInnerProps = {
  gameId: string
  sort: FeedSort
  creator: string | null
}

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
export function GameDetailPageInner(props: GameDetailPageInnerProps) {
  // Opens on every kind of media, like Library and the route preload.
  const search = useRouteSearch(parseGameSearch)
  const media = () => search().media ?? "all"
  const navigate = useNavigate()
  const viewerId = () => currentUser()?.id

  const game = createMemo(() => getGame(props.gameId))
  // The search changes with every query-string change (`?clip=` when the
  // viewer opens); the filter keeps its identity while its contents match,
  // so the list keeps the pages it has loaded.
  const filter = createMemo(
    () => gameFeedFilter(game().id, props.creator, media()),
    { equals: (a, b) => feedFilterId(a) === feedFilterId(b) },
  )
  // Creators across every media kind: when there are none the game has no
  // public posts at all, so there's nothing for the toolbar to filter.
  const allCreators = createMemo(() => readCreators(props.gameId, "all"))
  const showToolbar = () => allCreators()?.items.length !== 0

  const toolbar = () => (
    <PageToolbar rail={false}>
      <Loading fallback={null}>
        <GameCreatorChips
          gameId={props.gameId}
          sort={props.sort}
          creator={props.creator}
          media={media()}
        />
      </Loading>
      <div class="ml-auto flex shrink-0 items-center gap-2">
        <MediaFilterControl
          value={media()}
          onChange={(next) => {
            navigate(
              gamePageHref(
                props.gameId,
                gamePageSearch(props.sort, props.creator, next),
              ),
            )
          }}
        />

        <SortDropdown
          value={props.sort}
          options={CLIP_SORT_OPTIONS}
          contentClassName="w-40"
          renderOptionLink={(opt, active) => (linkProps) => (
            <a
              {...linkProps}
              href={gamePageHref(
                props.gameId,
                gamePageSearch(opt.key, props.creator, media()),
              )}
              data-active={active ? "true" : undefined}
            />
          )}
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
            sort={props.sort}
            viewerId={viewerId()}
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
  sort: FeedSort
  creator: string | null
  media: MediaFilter
}) {
  const creators = createMemo(
    async () => (await readCreators(props.gameId, props.media))?.items ?? [],
  )

  const options = createMemo<FilterChipOption<string>[]>(() => [
    { key: ALL_CREATORS, label: t("All users") },
    ...creators().map((row) => {
      const chip = userChipData(row)
      return {
        key: row.id,
        label: chip.name,
        icon: (
          <Avatar size="sm">
            <Show when={chip.avatar.src}>
              {(src) => <AvatarImage src={src()} alt="" />}
            </Show>
            <AvatarFallback
              style={{
                "background-color": chip.avatar.bg,
                color: chip.avatar.fg,
              }}
            />
          </Avatar>
        ),
      }
    }),
  ])

  return (
    <Show when={creators().length > 0}>
      <FilterChipRail
        options={options()}
        activeKey={props.creator ?? ALL_CREATORS}
        renderOptionLink={(opt) => (linkProps) => (
          <a
            {...linkProps}
            href={gamePageHref(
              props.gameId,
              gamePageSearch(
                props.sort,
                opt.key === ALL_CREATORS ? null : opt.key,
                props.media,
              ),
            )}
          />
        )}
      />
    </Show>
  )
}
