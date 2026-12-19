import { useNavigate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, For, Loading, Show } from "solid-js"

import { ClipGrid } from "@/components/clip/clip-grid"
import {
  FilterChipRail,
  type FilterChipOption,
} from "@/components/clip/filter-chip-rail"
import {
  MediaFilterControl,
  SortDropdown,
  type SortDropdownOption,
  ToolbarChipButton,
  ToolbarMenu,
} from "@/components/clip/toolbar-controls"
import { EmptyState } from "@/components/feedback/empty-state"
import { ListFooter } from "@/components/feedback/list-footer"
import { useUploadQueue } from "@/components/upload/upload-flow-queue-items"
import type { QueueItem } from "@/components/upload/upload-queue-types"
import { t } from "@/i18n"
import { type ClipRow, warmClipDetailCache } from "@/lib/clip-queries"
import {
  type LibrarySort,
  type LibrarySearch,
  librarySearchHref,
} from "@/lib/library-search"
import { AppMainColumn, AppMainScroll } from "@/ui/components/app-shell"
import { GameIcon } from "@/ui/components/game-icon"
import { LoadingState } from "@/ui/components/loading-state"
import { PageToolbar } from "@/ui/components/page-toolbar"
import {
  EyeIcon,
  GlobeIcon,
  Link2Icon,
  LockIcon,
  BanIcon,
  LayersIcon,
  SearchXIcon,
  SquareCheckIcon,
} from "@/ui/icons"

import { buildLibraryGroups, type LibraryGroupView } from "./library-data"
import { useLibraryEntries } from "./library-entries"
import { UploadedClipCard } from "./library-entry-cards"
import { libraryClipHref } from "./library-entry-navigation"
import {
  ClipPickOverlay,
  LibrarySelectionBar,
  useLibrarySelection,
  type LibrarySelection,
} from "./library-selection"

const VISIBILITY_OPTIONS = [
  { key: "any", label: t("Any visibility"), icon: EyeIcon },
  { key: "public", label: t("Public"), icon: GlobeIcon },
  { key: "unlisted", label: t("Unlisted"), icon: Link2Icon },
  { key: "private", label: t("Private"), icon: LockIcon },
] as const

const LIBRARY_SORT_OPTIONS: ReadonlyArray<SortDropdownOption<LibrarySort>> = [
  { key: "recent", label: t("Newest") },
  { key: "oldest", label: t("Oldest") },
]

export function LibraryPage(props: { search: LibrarySearch }) {
  const navigate = useNavigate()
  const uploadQueue = useUploadQueue()
  const { list, rows, query } = useLibraryEntries(() => props.search)
  const groups = createMemo(() => buildLibraryGroups(list.items()))
  const href = (changes: Partial<LibrarySearch>) =>
    librarySearchHref("/library", { ...props.search, ...changes })
  const transferByClipId = createMemo(
    () => new Map(uploadQueue().map((item) => [item.id, item])),
  )
  const selection = useLibrarySelection(rows)

  // Everything but the game chips and the Select toggle is known before the
  // first page lands, so the loading frame shows the same toolbar.
  const toolbarControls = (selectButton: JSX.Element) => (
    <div class="flex shrink-0 items-center gap-1 md:gap-2">
      <MediaFilterControl
        value={props.search.media}
        onChange={(media) => navigate(href({ media }))}
      />
      <ToolbarMenu
        options={VISIBILITY_OPTIONS}
        label={t("Visibility")}
        value={props.search.visibility}
        onChange={(visibility) => navigate(href({ visibility }))}
      />
      <Show when={selection.access.canManage()}>{selectButton}</Show>
      <SortDropdown
        value={props.search.sort}
        options={LIBRARY_SORT_OPTIONS}
        href={(sort) => href({ sort })}
      />
    </div>
  )
  const selectButton = () => (
    <ToolbarChipButton
      icon={<SquareCheckIcon />}
      label={t("Select")}
      onClick={() => selection.setPicking(true)}
    />
  )

  return (
    <Loading
      fallback={
        <AppMainColumn class="relative">
          <PageToolbar pinned rail={false}>
            <LibraryToolbar
              groups={[]}
              groupKey={null}
              onGroupChange={() => {}}
            />
            {toolbarControls(selectButton())}
          </PageToolbar>
          <AppMainScroll class="!pt-0">
            <section class="flex w-full flex-col gap-6">
              <LoadingState class="py-16" />
            </section>
          </AppMainScroll>
        </AppMainColumn>
      }
    >
      <AppMainColumn class="relative">
        <PageToolbar pinned rail={false}>
          <LibraryToolbar
            groups={groups()}
            groupKey={props.search.group}
            onGroupChange={(group) => navigate(href({ group }))}
          />
          {toolbarControls(
            <Show when={!selection.selecting()}>{selectButton()}</Show>,
          )}
        </PageToolbar>
        {/* While picking, the scroll end clears the floating action bar (on
            phones, the bar and the bottom nav under it) so the last row's
            pick boxes stay reachable. */}
        <AppMainScroll
          class={
            selection.selecting()
              ? "!pt-0 !pb-24 max-md:!pb-[calc(var(--bottomnav-h)+env(safe-area-inset-bottom)+6rem)]"
              : "!pt-0"
          }
        >
          <section class="flex w-full flex-col gap-6">
            <LibraryBody
              rows={rows()}
              transferByClipId={transferByClipId()}
              hasMore={list.hasMore()}
              hasAnything={list.items().length > 0}
              query={query()}
              selection={selection}
              onOpen={(row) => {
                warmClipDetailCache(row)
                navigate(libraryClipHref(row.id, props.search))
              }}
              onIntent={(row) => warmClipDetailCache(row)}
            />
            <ListFooter
              list={list}
              auto
              errorTitle={t("Couldn't load more clips")}
            />
          </section>
        </AppMainScroll>
        <LibrarySelectionBar selection={selection} total={rows().length} />
      </AppMainColumn>
    </Loading>
  )
}

function LibraryToolbar(props: {
  groups: LibraryGroupView[]
  groupKey: string | null
  onGroupChange: (groupKey: string | null) => void
}) {
  const options = (): FilterChipOption[] => [
    { key: null, label: t("All games") },
    ...props.groups.map((group) => ({
      key: group.key,
      label: group.label,
      renderIcon: () =>
        group.key === "none" ? (
          <BanIcon />
        ) : (
          <GameIcon src={group.iconUrl} name={group.label} />
        ),
    })),
  ]

  return (
    <FilterChipRail
      options={options()}
      activeKey={props.groupKey}
      onSelect={props.onGroupChange}
    />
  )
}

function LibraryBody(props: {
  rows: ClipRow[]
  transferByClipId: Map<string, QueueItem>
  hasMore: boolean
  hasAnything: boolean
  query: string
  selection: LibrarySelection
  onOpen: (row: ClipRow) => void
  onIntent: (row: ClipRow) => void
}) {
  return (
    <Show
      when={props.rows.length > 0}
      fallback={
        <Show when={!props.hasMore}>
          <Show
            when={props.hasAnything}
            fallback={
              <EmptyState
                icon={LayersIcon}
                size="lg"
                fill
                title={t("Your library is empty")}
                hint={t("Captures and clips will appear here.")}
              />
            }
          >
            <EmptyState
              icon={SearchXIcon}
              size="lg"
              fill
              title={t("No captures here")}
              hint={
                props.query.trim()
                  ? t("Try a different search or filter.")
                  : t("Pick another game or add a capture.")
              }
            />
          </Show>
        </Show>
      }
    >
      <ClipGrid>
        <For each={props.rows} keyed={(row) => row.id}>
          {(row) => (
            <UploadedClipCard
              row={row()}
              transfer={props.transferByClipId.get(row().id)}
              onOpen={() => props.onOpen(row())}
              onIntent={() => props.onIntent(row())}
              overlay={
                <ClipPickOverlay
                  title={row().title}
                  selected={props.selection.ids().has(row().id)}
                  selecting={props.selection.selecting()}
                  onToggle={() => props.selection.toggle(row().id)}
                />
              }
            />
          )}
        </For>
      </ClipGrid>
    </Show>
  )
}
