import { useNavigate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, For, Loading, Show } from "solid-js"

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
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/ui/components/input-group"
import { LoadingState } from "@/ui/components/loading-state"
import { PageToolbar } from "@/ui/components/page-toolbar"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/ui/components/popover"
import {
  EyeIcon,
  GlobeIcon,
  Link2Icon,
  LockIcon,
  BanIcon,
  LayersIcon,
  SearchIcon,
  SearchXIcon,
  SquareCheckIcon,
  XIcon,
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
  const { list, rows } = useLibraryEntries(() => props.search)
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
      <LibrarySearchControl
        query={props.search.q}
        onChange={(q) => navigate(href({ q }), { replace: true })}
      />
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
              query={props.search.q}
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

/** Finds any of the user's own clips; the header's search only has public ones. */
function LibrarySearchControl(props: {
  query: string
  onChange: (query: string) => void
}) {
  const [open, setOpen] = createSignal(false)
  return (
    <Popover open={open()} onOpenChange={setOpen}>
      <PopoverTrigger
        render={(triggerProps) => (
          <ToolbarChipButton
            {...triggerProps}
            icon={<SearchIcon />}
            label={props.query.trim() || t("Search")}
            aria-label={t("Search library")}
            data-active={props.query.trim() ? "" : undefined}
          />
        )}
      />
      <PopoverContent
        align="end"
        sideOffset={6}
        aria-label={t("Search library")}
        class="border-border-strong border p-1.5 ring-0"
      >
        <LibrarySearchField {...props} onDone={() => setOpen(false)} />
      </PopoverContent>
    </Popover>
  )
}

function LibrarySearchField(props: {
  query: string
  onChange: (query: string) => void
  onDone: () => void
}) {
  let input: HTMLInputElement | undefined
  return (
    <InputGroup>
      <InputGroupAddon>
        <SearchIcon />
      </InputGroupAddon>
      <InputGroupInput
        ref={(element) => (input = element)}
        value={props.query}
        onInput={(event) => props.onChange(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key !== "Enter" || event.isComposing) return
          // Focus returns to the trigger, which this key press would reopen.
          event.preventDefault()
          props.onDone()
        }}
        placeholder={t("Title, game or description")}
        aria-label={t("Search library")}
      />
      <Show when={props.query}>
        <InputGroupAddon align="inline-end">
          <InputGroupButton
            size="icon-xs"
            aria-label={t("Clear search")}
            onClick={() => {
              props.onChange("")
              input?.focus()
            }}
          >
            <XIcon />
          </InputGroupButton>
        </InputGroupAddon>
      </Show>
    </InputGroup>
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
