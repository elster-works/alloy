import { useNavigate } from "@solidjs/router"
import { Dynamic } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Show,
  type Accessor,
} from "solid-js"

import type { SearchResults } from "@/api/schema.gen"
import { useActiveOption } from "@/hooks/use-active-option"
import { t } from "@/i18n"
import { gameHref, userProfileHref } from "@/lib/app-paths"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import { errorMessage } from "@/lib/error-message"
import { fetchSearchResults } from "@/lib/search-api"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import { HEADER_ICON_BUTTON_CLASS_NAME } from "@/ui/components/app-header"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
  DialogTrigger,
} from "@/ui/components/dialog"
import { FilmIcon, GamepadIcon, SearchIcon, UserIcon, XIcon } from "@/ui/icons"

import {
  EmptyBlock,
  SearchLoadingBar,
  SearchResultGroup,
  SearchResultItem,
  SearchResultsSkeleton,
  type SearchResult,
} from "./search-result-items"

const SEARCH_DEBOUNCE_MS = 180

// Keep previous results visible while loading, including on request failure.
// The dialog must stay outside the page's loading boundary.
function useSearchRequest(query: Accessor<string>) {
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

/** The header's search button and the dialog it opens, also on Ctrl/⌘ K. */
export function HeaderSearch() {
  const [open, setOpen] = createSignal(false)
  return (
    <Dialog open={open()} onOpenChange={setOpen}>
      <DialogTrigger
        shortcut="mod+k"
        aria-label={t("Search")}
        title={`${t("Search")} (${isMacPlatform() ? "⌘K" : t("Ctrl K")})`}
        class={HEADER_ICON_BUTTON_CLASS_NAME}
      >
        <SearchIcon />
      </DialogTrigger>
      {/* Held near the top, so the field stays put while results come in. */}
      <DialogContent class="top-2 flex max-h-[calc(100dvh-1rem)] w-[calc(100vw-1rem)] max-w-[600px] translate-y-0 flex-col sm:top-[14vh] sm:max-h-[72vh]">
        <DialogTitle class="sr-only">{t("Search")}</DialogTitle>
        <SearchPanel onClose={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  )
}

/** Mounted for as long as the dialog is open, so every search starts empty. */
function SearchPanel(props: { onClose: () => void }) {
  const navigate = useNavigate()
  const openClipDialog = useOpenClipDialog()
  const listboxId = createUniqueId()

  const [input, setInput] = createSignal("")
  const query = () => input().trim()
  const debouncedInput = useDebouncedValue(input, SEARCH_DEBOUNCE_MS)
  const debouncedQuery = () => debouncedInput().trim()
  const request = useSearchRequest(debouncedQuery)
  const options = createMemo(() => searchOptions(request.data(), listboxId))
  const flat = () => options().flat
  const active = useActiveOption(flat)

  const showResults = () => query().length > 0
  const hasListbox = () => showResults() && flat().length > 0
  const activeOptionId = () =>
    hasListbox() ? flat()[active.activeIndex()]?.id : undefined

  // Pending covers both the debounce gap (the live query hasn't settled yet)
  // and an in-flight request for the settled query. Treating the gap as
  // pending stops the dialog flashing "No matches" before the search has
  // even started.
  const pending = () => request.fetching() || query() !== debouncedQuery()

  // The arrow keys can walk past the edge of the scrolled list.
  createEffect(activeOptionId, (id) => {
    if (id) document.getElementById(id)?.scrollIntoView({ block: "nearest" })
  })

  function commit(item: SearchResult) {
    props.onClose()
    if (item.kind === "game") navigate(gameHref(item.row.slug))
    else if (item.kind === "user") navigate(userProfileHref(item.row.username))
    else openClipDialog(item.row.id, item.row.gameRef?.slug ?? null)
  }

  function onKeyDown(event: KeyboardEvent) {
    if (!hasListbox()) return
    if (event.key === "ArrowDown") {
      event.preventDefault()
      active.move(1)
    } else if (event.key === "ArrowUp") {
      event.preventDefault()
      active.move(-1)
    } else if (event.key === "Enter" && !event.isComposing) {
      const item = flat()[active.activeIndex()]
      if (!item) return
      event.preventDefault()
      commit(item)
    }
  }

  return (
    <>
      <div class="flex h-14 shrink-0 items-center gap-3 pr-2 pl-4">
        <SearchIcon class="text-foreground-muted size-5 shrink-0" />
        <input
          placeholder={t("Search clips, games and users")}
          value={input()}
          aria-label={t("Search")}
          role="combobox"
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-expanded={hasListbox() ? "true" : "false"}
          aria-controls={hasListbox() ? listboxId : undefined}
          aria-activedescendant={activeOptionId()}
          autocomplete="off"
          spellcheck={false}
          onInput={(event) => setInput(event.currentTarget.value)}
          onKeyDown={onKeyDown}
          class="text-foreground placeholder:text-foreground-faint h-full min-w-0 flex-1 bg-transparent text-lg outline-none"
        />
        <DialogClose
          aria-label={t("Close")}
          title={t("Close")}
          class={HEADER_ICON_BUTTON_CLASS_NAME}
        >
          <XIcon />
        </DialogClose>
      </div>
      <Show when={showResults()}>
        <div class="border-border relative flex min-h-0 flex-col border-t">
          <Show when={pending()}>
            <SearchLoadingBar />
          </Show>
          <Show
            when={flat().length > 0}
            fallback={
              <SearchStatus
                error={request.error()}
                query={debouncedQuery()}
                pending={pending()}
              />
            }
          >
            <div
              id={listboxId}
              role="listbox"
              aria-label={t("Search results")}
              class="flex min-h-0 flex-col overflow-y-auto py-1"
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
    </>
  )
}

function isMacPlatform() {
  return /mac|iphone|ipad|ipod/i.test(globalThis.navigator?.platform ?? "")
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
