import { useNavigate } from "@solidjs/router"
import { Dynamic } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Show,
} from "solid-js"

import type { SearchResults } from "@/api/schema.gen"
import { useActiveOption } from "@/hooks/use-active-option"
import { t } from "@/i18n"
import { gameHref, userProfileHref } from "@/lib/app-paths"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import { errorMessage } from "@/lib/error-message"
import { fetchSearchResults } from "@/lib/search-api"
import { FilmIcon, GamepadIcon, SearchIcon, UserIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  appSearch as search,
  deferredSearchQuery as deferredQuery,
} from "./app-search"
import { SearchField } from "./search-field"
import {
  EmptyBlock,
  SearchLoadingBar,
  SearchResultGroup,
  SearchResultItem,
  SearchResultsSkeleton,
  type SearchResult,
} from "./search-result-items"

// Keep previous results visible while loading, including on request failure.
// The popover must stay outside the page's loading boundary.
function useHeaderSearch() {
  const query = () => (search.open() ? deferredQuery() : "")
  const [data, setData] = createSignal<SearchResults | null>(null)
  const [error, setError] = createSignal<unknown>(null)
  // The query whose request last finished. Only the request's own callbacks
  // write; "fetching" is derived from it, so a new query reads as in flight
  // in the same frame it appears.
  const [settled, setSettled] = createSignal("")

  createEffect(query, (q) => {
    if (!q) return
    const controller = new AbortController()
    fetchSearchResults(q, controller.signal).then(
      (results) => {
        if (controller.signal.aborted) return
        setData(results)
        setError(null)
        setSettled(q)
      },
      (cause: unknown) => {
        if (controller.signal.aborted) return
        setError(cause)
        setSettled(q)
      },
    )
    return () => {
      controller.abort()
    }
  })

  const fetching = () => query() !== "" && settled() !== query()
  return { data, error, fetching }
}

// Keyboard navigation and the grouped list share the same option objects.
function searchOptions(data: SearchResults | null, listboxId: string) {
  const flat: (SearchResult & { id: string; index: number })[] = []
  function option(result: SearchResult) {
    const key = encodeURIComponent(`${result.kind}:${result.row.id}`)
    const item = {
      ...result,
      id: `${listboxId}-option-${key}`,
      index: flat.length,
    }
    flat.push(item)
    return item
  }
  const groups = data
    ? [
        {
          key: "games",
          label: () => t("Games"),
          icon: GamepadIcon,
          items: data.games.map((row) => option({ kind: "game", row })),
        },
        {
          key: "users",
          label: () => t("Users"),
          icon: UserIcon,
          items: data.users.map((row) => option({ kind: "user", row })),
        },
        {
          key: "clips",
          label: () => t("Clips"),
          icon: FilmIcon,
          items: data.clips.map((row) => option({ kind: "clip", row })),
        },
      ]
    : []
  return { flat, groups: groups.filter((group) => group.items.length > 0) }
}

export function HeaderSearch() {
  const navigate = useNavigate()
  const openClipDialog = useOpenClipDialog()
  const listboxId = createUniqueId()

  const trimmedQuery = () => search.query().trim()
  const request = useHeaderSearch()
  const options = createMemo(() => searchOptions(request.data(), listboxId))
  const flat = () => options().flat
  const active = useActiveOption(flat)

  const showPopover = () => search.open() && trimmedQuery().length > 0
  const hasListbox = () => showPopover() && flat().length > 0
  const activeOptionId = () =>
    hasListbox() ? flat()[active.activeIndex()]?.id : undefined

  // Pending covers both the debounce gap (the live query hasn't reached
  // `deferredQuery` yet) and an in-flight request for the settled query.
  // Treating the gap as pending stops the popover flashing "No matches"
  // before the search has even started.
  const pending = () => request.fetching() || trimmedQuery() !== deferredQuery()

  function commit(item: SearchResult) {
    // Clear before navigating so the old query never shows on the next page.
    search.clear()
    if (item.kind === "game") navigate(gameHref(item.row.slug))
    else if (item.kind === "user") navigate(userProfileHref(item.row.username))
    else openClipDialog(item.row.id, item.row.gameRef?.slug ?? null)
  }

  function onKeyDown(event: KeyboardEvent) {
    if (!search.open()) return
    if (event.key === "Escape") {
      event.preventDefault()
      search.clear()
      return
    }
    const items = flat()
    if (items.length === 0) return
    if (event.key === "ArrowDown") {
      event.preventDefault()
      active.move(1)
    } else if (event.key === "ArrowUp") {
      event.preventDefault()
      active.move(-1)
    } else if (event.key === "Enter") {
      const item = items[active.activeIndex()]
      if (!item) return
      event.preventDefault()
      commit(item)
    }
  }

  return (
    <SearchField
      listboxId={hasListbox() ? listboxId : undefined}
      activeId={activeOptionId()}
      showPopover={showPopover()}
      onKeyDown={onKeyDown}
    >
      <Show when={showPopover()}>
        <div
          role="presentation"
          class={cn(
            "absolute top-[calc(100%+0.5rem)] right-0 left-0 z-50",
            "bg-popover text-popover-foreground border-border-strong overflow-hidden rounded-lg border shadow-md",
            "animate-in animation-duration-100 fade-in-0 zoom-in-95",
          )}
          onMouseDown={(event) => event.preventDefault()}
        >
          <Show when={pending()}>
            <SearchLoadingBar />
          </Show>
          <Show
            when={flat().length > 0}
            fallback={
              <SearchStatus
                error={request.error()}
                query={deferredQuery()}
                pending={pending()}
              />
            }
          >
            <div
              id={listboxId}
              role="listbox"
              aria-label={t("Search results")}
              class="flex max-h-[70vh] flex-col overflow-y-auto pt-0.5 font-sans"
            >
              <For each={options().groups} keyed={(group) => group.key}>
                {(group) => (
                  <SearchResultGroup
                    label={group().label()}
                    icon={<Dynamic component={group().icon} />}
                  >
                    <For each={group().items} keyed={(item) => item.id}>
                      {(item) => (
                        <li role="presentation">
                          <SearchResultItem
                            result={item()}
                            id={item().id}
                            active={active.activeIndex() === item().index}
                            onHover={() => active.highlight(item().index)}
                            onSelect={() => commit(item())}
                          />
                        </li>
                      )}
                    </For>
                  </SearchResultGroup>
                )}
              </For>
            </div>
          </Show>
        </div>
      </Show>
    </SearchField>
  )
}

// Keep any previous results on screen during a request. Only an empty list
// needs a skeleton or a status message.
function SearchStatus(props: {
  query: string
  pending: boolean
  error: unknown
}) {
  return (
    <output class="block">
      <Show when={!props.pending} fallback={<SearchResultsSkeleton />}>
        <Show
          when={props.error}
          fallback={
            <EmptyBlock
              icon={<SearchIcon />}
              title={t("No matches")}
              hint={t(
                "Nothing found for {query}. Try a different title, game, file, or user.",
                { query: `"${props.query}"` },
              )}
            />
          }
        >
          {(error) => (
            <EmptyBlock
              icon={<SearchIcon />}
              title={t("Couldn't search")}
              hint={errorMessage(error(), t("Search failed"))}
            />
          )}
        </Show>
      </Show>
    </output>
  )
}
