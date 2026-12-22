import { createMemo, createSignal, For, onSettled, Show } from "solid-js"

import type { CatalogGameSearchResult, GameRef } from "@/api/schema.gen"
import { t, tp } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { resolveGame, searchGames, searchLocalGames } from "@/lib/game-queries"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import { useSearchResults } from "@/lib/use-search-results"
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

const INLINE_PICKER_INPUT_CLASS = cn(
  // Same shape, padding and type as the display Chip, so opening the picker
  // swaps the label for a caret without the control changing size or weight.
  "h-8! rounded-full border-border bg-surface text-sm leading-4 font-medium sm:h-8!",
  "[&_[data-slot=input-group-addon]]:py-0",
  "[&_[data-slot=input-group-addon][data-align=inline-start]]:pl-3",
  "[&_[data-slot=combobox-input]]:text-sm",
  "[&_[data-slot=combobox-input]]:leading-4",
  "[&_[data-slot=combobox-input]]:font-medium",
  // Center the input's line box with flex like the display chip's text span.
  // A stretched (h-full) native input centers text by font ascent/descent,
  // which Chromium rounds differently from the chip's line-box centering,
  // so the game name jumps a pixel when the picker opens.
  "[&_[data-slot=combobox-input]]:h-auto",
  "[&_[data-slot=combobox-input]]:pl-2!",
  "[&_[data-slot=combobox-input]]:pr-3.5!",
  "[&_[data-slot=combobox-input]]:placeholder:text-foreground-muted",
  "[&_svg:not([class*='size-'])]:size-4",
)

type GameOption = GameRef | CatalogGameSearchResult

function isLocal(item: GameOption): item is GameRef {
  return typeof item.id === "string"
}

const PAGE_SIZE = 6

export function GameCombobox(props: {
  value: GameRef | null
  onChange: (next: GameRef) => void
  disabled: boolean
}) {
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

  // Clearing only empties the query: the saved game stays until another is
  // picked or the owner of this control removes it. A remote choice stands in
  // for the saved game while the server resolves it.
  const [override, setOverride] = createSignal<
    | { kind: "pending"; item: CatalogGameSearchResult }
    | { kind: "cleared"; from: GameRef | null }
    | null
  >(null)
  const resolving = () => override()?.kind === "pending"

  // Paging restarts with every new query.
  const [page, setPage] = createSignal({ query: "", count: PAGE_SIZE })
  const visibleCount = () =>
    page().query === debouncedQuery() ? page().count : PAGE_SIZE

  let anchor: HTMLDivElement | undefined
  onSettled(() => {
    anchor?.querySelector("input")?.focus()
  })

  const handlePick = (picked: GameOption | null) => {
    if (!picked) {
      setOverride({ kind: "cleared", from: props.value })
      setInputValue("")
      return
    }

    setInputValue(picked.name)
    if (isLocal(picked)) {
      setOverride(null)
      props.onChange(picked)
      return
    }
    setOverride({ kind: "pending", item: picked })
    const replaced = props.value
    resolveGame(picked.id).then(
      (row) => {
        setOverride(null)
        // A game removed or chosen elsewhere in the meantime stands.
        if (props.value === replaced) props.onChange(row)
      },
      (cause: unknown) => {
        setOverride(null)
        setInputValue(externalName())
        toast.error(errorMessage(cause, t("Couldn't add game")))
      },
    )
  }

  const effectiveItems = createMemo(() => {
    const q = normalizeGameSearchText(debouncedQuery())
    const local = new Map<string, GameRef>()
    const selected = props.value
    if (q && selected && normalizeGameSearchText(selected.name).includes(q))
      local.set(selected.id, selected)
    for (const game of localSearch.items()) {
      if (!local.has(game.id)) local.set(game.id, game)
    }

    // Only offer remote games that don't already have a local row.
    const known = [...local.values()]
    const catalogIds = new Set(known.map((game) => game.steamgriddbId))
    const remote =
      normalizeGameSearchText(inputValue()) === q
        ? catalogSearch.items().filter((game) => !catalogIds.has(game.id))
        : []
    return rankGameComboboxItems([...known, ...remote], q)
  })

  const visibleItems = createMemo(() =>
    effectiveItems().slice(0, visibleCount()),
  )
  const options = createMemo(() =>
    visibleItems().map((value) => ({ value, label: value.name })),
  )

  const controlledValue = createMemo(() => {
    const current = override()
    if (current?.kind === "cleared" && current.from === props.value) return null
    const selected = current?.kind === "pending" ? current.item : props.value
    if (
      selected?.name &&
      inputValue().trim().toLowerCase() !== selected.name.trim().toLowerCase()
    )
      return null
    return selected
  })

  const isDisabled = () => props.disabled || resolving()

  const emptyMessage = () => {
    if (localSearch.error()) return t("Couldn't load games")
    if (catalogSearch.error()) return t("Couldn't reach SteamGridDB")
    if (debouncedQuery().trim().length === 0) return t("Start typing to search")
    return t("No matches")
  }

  return (
    <div ref={(el) => (anchor = el)} class="relative w-full">
      <Combobox<GameOption>
        items={options()}
        value={controlledValue()}
        onValueChange={handlePick}
        query={inputValue()}
        onQueryChange={(query) => setInputValue(query)}
        itemToLabel={(item) => item.name}
        itemToValue={(item) => (isLocal(item) ? item.id : `sgdb:${item.id}`)}
        isItemEqualToValue={(a, b) => a.id === b.id}
        // The server already narrowed the list.
        filter={false}
        disabled={isDisabled()}
        autoHighlight
      >
        <ComboboxInput
          class={INLINE_PICKER_INPUT_CLASS}
          placeholder={t("Search game...")}
          disabled={isDisabled()}
          aria-label={t("Game")}
          aria-busy={
            localSearch.fetching() || catalogSearch.fetching() || resolving()
              ? "true"
              : undefined
          }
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

function GameSearchResultYear(props: { item: GameOption }) {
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
  items: GameOption[],
  normalizedQuery: string,
): GameOption[] {
  if (!normalizedQuery) return items

  return items
    .map((item) => {
      const name = normalizeGameSearchText(item.name)
      let score = 0

      if (name === normalizedQuery) score += 1000
      else if (name.startsWith(normalizedQuery)) score += 600
      else if (name.includes(normalizedQuery)) score += 250

      if (isLocal(item)) {
        score += 140
      } else {
        const types = item.types?.map((type) => type.toLowerCase()) ?? []
        if (item.verified) score += 80
        if (types.includes("game")) score += 40
        if (types.some((type) => ["dlc", "demo", "mod"].includes(type)))
          score -= 160
      }

      return { item, score }
    })
    .sort((a, b) => b.score - a.score)
    .map(({ item }) => item)
}

function releaseYearFromDateString(
  value: string | null | undefined,
): string | null {
  if (!value) return null
  const year = new Date(value).getUTCFullYear()
  return Number.isFinite(year) ? String(year) : null
}
