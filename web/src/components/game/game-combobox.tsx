import {
  createEffect,
  createMemo,
  createSignal,
  For,
  onSettled,
  Show,
  type Accessor,
} from "solid-js"

import type { CatalogGameSearchResult, GameRef } from "@/api/schema.gen"
import { t, tp } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { resolveGame, searchGames, searchLocalGames } from "@/lib/game-queries"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/ui/components/combobox"
import { GameIcon } from "@/ui/components/game-icon"
import { InputGroupAddon } from "@/ui/components/input-group"
import { SearchIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

type SearchState<T> = {
  /** The query `items` and `error` answer. */
  query: string
  items: readonly T[]
  error: unknown
}

type SearchResults<T> = {
  /** Results for the current query, or the last settled ones (see `keepPrevious`). */
  items: Accessor<readonly T[]>
  /** Why the current query failed, or null. */
  error: Accessor<unknown>
  /** A request for the current query is in flight. */
  fetching: Accessor<boolean>
}

/**
 * Runs `search` (a router `query`, so repeats come from its cache) for every
 * value of `query`, and keeps the answer in signals rather than an async
 * memo: a search box must not hand its pending state to a `<Loading>`
 * boundary, which would swap the input for a fallback on every keystroke.
 * Answers to superseded queries are dropped. With `keepPrevious`, the last
 * results stay while the next query loads.
 */
export function useSearchResults<T>(
  query: Accessor<string>,
  search: (query: string) => Promise<readonly T[]>,
  options: { keepPrevious?: boolean } = {},
): SearchResults<T> {
  const [state, setState] = createSignal<SearchState<T>>({
    query: "",
    items: [],
    error: null,
  })
  const [pending, setPending] = createSignal<string | null>(null)
  let latest = 0

  createEffect(query, (q) => {
    const request = ++latest
    setPending(q)
    search(q).then(
      (items) => {
        if (request !== latest) return
        setState({ query: q, items, error: null })
        setPending(null)
      },
      (error: unknown) => {
        if (request !== latest) return
        setState({ query: q, items: [], error })
        setPending(null)
      },
    )
  })

  const current = () => {
    const value = state()
    if (value.query === query()) return value
    return options.keepPrevious && query().trim()
      ? { ...value, error: null }
      : null
  }

  return {
    items: () => current()?.items ?? [],
    error: () => current()?.error ?? null,
    fetching: () => pending() !== null,
  }
}

type GameComboboxItem = {
  /** List key + equality id: a game uuid, or `sgdb:<id>` for remote-only rows. */
  id: string
  name: string
  releaseDate?: string | null
  types?: string[] | null
  verified?: boolean | null
  iconUrl?: string | null
  logoUrl?: string | null
  /** Set when the game already exists locally — picking is instant. */
  game?: GameRef
  /** SteamGridDB id for remote-only results that still need resolving. */
  steamgriddbId?: number
}

const PAGE_SIZE = 6

interface GameComboboxProps {
  /** Currently picked game, or null when unset. */
  value: GameRef | null
  onChange: (next: GameRef | null) => void
  /** Visually dim + block interaction. Used while the parent is saving. */
  disabled?: boolean
  /** Optional placeholder for the unpicked state. */
  placeholder?: string
  allowClear?: boolean
  invalid?: boolean
  focusOnMount?: boolean
  /**
   * Extra classes on the wrapping element so callers can size the input
   * to match their form layout without overriding the combobox internals.
   */
  class?: string
  inputClassName?: string
}

function itemFromGame(game: GameRef): GameComboboxItem {
  return {
    id: game.id,
    name: game.name,
    releaseDate: game.releaseDate,
    iconUrl: game.iconUrl,
    logoUrl: game.logoUrl,
    game,
  }
}

function itemFromCatalog(result: CatalogGameSearchResult): GameComboboxItem {
  return {
    id: `sgdb:${result.id}`,
    name: result.name,
    releaseDate: result.releaseDate,
    types: result.types,
    verified: result.verified,
    iconUrl: result.iconUrl,
    logoUrl: result.logoUrl,
    steamgriddbId: result.id,
  }
}

export function GameCombobox(props: GameComboboxProps) {
  const allowClear = () => props.allowClear ?? true

  // Input text is controlled so a picked value can show the game name. A new
  // name from the parent replaces the text; the memo keeps an unchanged name
  // (a refetched but equal game) from overwriting what is being typed.
  const externalName = createMemo(() => props.value?.name ?? "")
  const [inputValue, setInputValue] = createSignal(() => externalName())
  const debouncedQuery = useDebouncedValue(inputValue, 200)

  const localSearch = useSearchResults(debouncedQuery, searchLocalGames, {
    keepPrevious: true,
  })
  const catalogSearch = useSearchResults(debouncedQuery, searchGames, {
    keepPrevious: true,
  })

  const [resolving, setResolving] = createSignal(false)

  // What the input shows instead of `value`: a remote pick still resolving, or
  // an emptied input when clearing isn't allowed. The clear holds until the
  // parent passes a different value.
  const [override, setOverride] = createSignal<
    | { kind: "pending"; item: GameComboboxItem }
    | { kind: "cleared"; from: GameRef | null }
    | null
  >(null)
  const pendingItem = () => {
    const current = override()
    return current?.kind === "pending" ? current.item : null
  }
  const cleared = () => {
    const current = override()
    return current?.kind === "cleared" && current.from === props.value
  }

  // Paging restarts with every new query.
  const [page, setPage] = createSignal({ query: "", count: PAGE_SIZE })
  const visibleCount = () =>
    page().query === debouncedQuery() ? page().count : PAGE_SIZE

  let anchor: HTMLDivElement | undefined
  onSettled(() => {
    if (props.focusOnMount) anchor?.querySelector("input")?.focus()
  })

  const handlePick = (picked: GameComboboxItem | null) => {
    if (picked === null) {
      if (!allowClear()) {
        setOverride({ kind: "cleared", from: props.value })
        setInputValue("")
        return
      }
      setOverride(null)
      setInputValue("")
      props.onChange(null)
      return
    }
    setInputValue(picked.name)
    // Local/custom games are already resolved — attach them directly. Only
    // remote-only SteamGridDB results need a resolve round-trip to mint a row.
    if (picked.game) {
      setOverride(null)
      props.onChange(picked.game)
      return
    }
    const steamgriddbId = picked.steamgriddbId
    if (steamgriddbId == null) {
      setOverride(null)
      return
    }
    setOverride({ kind: "pending", item: picked })
    setResolving(true)
    resolveGame(steamgriddbId).then(
      (row) => {
        setResolving(false)
        setOverride(null)
        props.onChange(row)
      },
      (cause: unknown) => {
        setResolving(false)
        setOverride(null)
        // Roll the input back to whatever the parent still thinks is
        // selected — we couldn't finish the handshake.
        setInputValue(props.value?.name ?? "")
        toast.error(errorMessage(cause, t("Couldn't add game")))
      },
    )
  }

  const effectiveItems = createMemo<GameComboboxItem[]>(() => {
    const q = normalizeGameSearchText(debouncedQuery())
    const inputQuery = normalizeGameSearchText(inputValue())
    const steamgriddbResults = inputQuery === q ? catalogSearch.items() : []
    const value = props.value
    const currentMatch: GameComboboxItem[] =
      q.length > 0 &&
      value !== null &&
      normalizeGameSearchText(value.name).includes(q)
        ? [itemFromGame(value)]
        : []

    // Local catalogue rows (custom + SteamGridDB) are already resolved.
    const localMatches = localSearch.items().map(itemFromGame)

    const knownMatches = [...currentMatch, ...localMatches].filter(
      (item, index, items) =>
        items.findIndex((candidate) => candidate.id === item.id) === index,
    )
    // Drop remote results already covered by a local row (same SteamGridDB id),
    // then rank the combined set locally so local rows interleave correctly.
    const knownSteamGridDBIds = new Set(
      knownMatches
        .map((m) => m.game?.steamgriddbId)
        .filter((id): id is number => id != null),
    )
    const steamgriddbOnly = steamgriddbResults
      .filter((r) => !knownSteamGridDBIds.has(r.id))
      .map(itemFromCatalog)

    return rankGameComboboxItems([...knownMatches, ...steamgriddbOnly], q)
  })

  const visibleItems = createMemo(() =>
    effectiveItems().slice(0, visibleCount()),
  )

  // One object per committed game, so the combobox sees a stable value.
  const committedValue = createMemo(() =>
    props.value ? itemFromGame(props.value) : null,
  )

  const controlledValue = createMemo<GameComboboxItem | null>(() => {
    const selectedName = pendingItem()?.name ?? committedValue()?.name ?? ""
    const editingSelectedName =
      selectedName.length > 0 &&
      inputValue().trim().toLowerCase() !== selectedName.trim().toLowerCase()
    return cleared() || editingSelectedName
      ? null
      : (pendingItem() ?? committedValue())
  })

  const isDisabled = () => (props.disabled ?? false) || resolving()

  const emptyMessage = () => {
    if (localSearch.error()) return t("Couldn't load games")
    if (catalogSearch.error()) return t("Couldn't reach SteamGridDB")
    if (debouncedQuery().trim().length === 0) return t("Start typing to search")
    return t("No matches")
  }

  return (
    <div ref={(el) => (anchor = el)} class={cn("relative", props.class)}>
      <Combobox<GameComboboxItem>
        items={visibleItems()}
        value={controlledValue()}
        onValueChange={handlePick}
        query={inputValue()}
        onQueryChange={(query) => setInputValue(query)}
        itemToLabel={(item) => item.name}
        itemToValue={(item) => item.id}
        isItemEqualToValue={(a, b) => a.id === b.id}
        // The server already narrowed the list.
        filter={false}
        disabled={isDisabled()}
        autoHighlight
      >
        <ComboboxInput
          class={props.inputClassName}
          placeholder={props.placeholder ?? t("Search games")}
          showTrigger={false}
          showClear={allowClear() && controlledValue() !== null}
          disabled={isDisabled()}
          aria-label={t("Game")}
          aria-busy={
            localSearch.fetching() || catalogSearch.fetching() || resolving()
              ? "true"
              : undefined
          }
          aria-invalid={props.invalid ? "true" : undefined}
        >
          <Show
            when={controlledValue()}
            fallback={
              <InputGroupAddon align="inline-start">
                <SearchIcon class="text-foreground-faint size-4" />
              </InputGroupAddon>
            }
          >
            {(selected) => (
              <InputGroupAddon align="inline-start">
                <GameIcon
                  src={selected().iconUrl ?? selected().logoUrl}
                  name={selected().name}
                />
              </InputGroupAddon>
            )}
          </Show>
        </ComboboxInput>
        <ComboboxContent
          side="bottom"
          anchor={() => anchor}
          class="min-w-[360px]"
        >
          <ComboboxList>
            <For each={visibleItems()} keyed={(item) => item.id}>
              {(item) => (
                <ComboboxItem
                  value={item()}
                  label={item().name}
                  class="h-8 items-center gap-2 py-0 pr-9 pl-2.5"
                >
                  <GameIcon
                    src={item().iconUrl ?? item().logoUrl}
                    name={item().name}
                    class="size-4 rounded-sm [&_img]:object-contain"
                  />
                  <span class="flex min-w-0 flex-1 items-center gap-1.5">
                    <span class="text-foreground min-w-0 truncate text-sm leading-4 font-semibold">
                      {item().name}
                    </span>
                    <GameSearchResultYear item={item()} />
                  </span>
                </ComboboxItem>
              )}
            </For>
            <Show when={effectiveItems().length > visibleCount()}>
              <button
                type="button"
                onMouseDown={(e) => {
                  // Keep the input focused so the list doesn't close.
                  e.preventDefault()
                }}
                onClick={() => {
                  setPage({
                    query: debouncedQuery(),
                    count: Math.min(
                      visibleCount() + PAGE_SIZE,
                      effectiveItems().length,
                    ),
                  })
                }}
                class={cn(
                  "flex w-full items-center justify-center rounded-md py-2 text-xs",
                  "text-foreground-muted hover:bg-accent hover:text-accent-foreground",
                )}
              >
                {tp(
                  Math.min(PAGE_SIZE, effectiveItems().length - visibleCount()),
                  "Show one more",
                  "Show {count} more",
                )}
              </button>
            </Show>
            <ComboboxEmpty>{emptyMessage()}</ComboboxEmpty>
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    </div>
  )
}

function GameSearchResultYear(props: { item: GameComboboxItem }) {
  return (
    <Show when={releaseYearFromDateString(props.item.releaseDate)}>
      {(year) => (
        <span class="text-foreground-faint min-w-0 truncate text-xs">
          {"-"}
          {year()}
        </span>
      )}
    </Show>
  )
}

function normalizeGameSearchText(value: string): string {
  return value
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[™®©]/g, "")
    .replace(/[^a-zA-Z0-9]+/g, " ")
    .trim()
    .toLowerCase()
}

function rankGameComboboxItems(
  items: GameComboboxItem[],
  normalizedQuery: string,
): GameComboboxItem[] {
  if (!normalizedQuery) return items

  return items
    .map((item, index) => {
      const name = normalizeGameSearchText(item.name)
      const types = item.types?.map((type) => type.toLowerCase()) ?? []
      let score = 0

      if (name === normalizedQuery) score += 1000
      else if (name.startsWith(normalizedQuery)) score += 600
      else if (name.includes(normalizedQuery)) score += 250

      if (item.game) score += 140
      if (item.verified) score += 80
      if (types.includes("game")) score += 40
      if (types.some((type) => ["dlc", "demo", "mod"].includes(type))) {
        score -= 160
      }

      return { item, index, score }
    })
    .sort((a, b) => b.score - a.score || a.index - b.index)
    .map(({ item }) => item)
}

function releaseYearFromDateString(
  value: string | null | undefined,
): string | null {
  if (!value) return null
  const year = new Date(value).getUTCFullYear()
  return Number.isFinite(year) ? String(year) : null
}
