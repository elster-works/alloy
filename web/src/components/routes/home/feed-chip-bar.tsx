import { createDeferred } from "solid-js"

import type { FeedChipList } from "@/api/schema.gen"
import { GameFilterRail } from "@/components/routes/game-filter-rail"
import { getFeedChips, type FeedFilter } from "@/lib/feed-queries"
import type { FeedSearch } from "@/lib/feed-search"
import { searchHref } from "@/lib/route-search"

type FeedChipBarProps = {
  to: "/" | "/screenshots"
  filter: FeedFilter
  search: FeedSearch
}

const NO_CHIPS: FeedChipList = { items: [] }

export function FeedChipBar(props: FeedChipBarProps) {
  // Never suspends: until the chips load (or if they fail) the rail holds
  // only "All games".
  const chips = createDeferred(
    async () => {
      try {
        return await getFeedChips(props.filter.media)
      } catch {
        return NO_CHIPS
      }
    },
    { loadingValue: NO_CHIPS },
  )

  return (
    <GameFilterRail
      games={chips().items}
      gameKey={(game) => game.id}
      activeGame={
        props.filter.kind === "game" ? (props.filter.gameId ?? null) : null
      }
      // Switching the game keeps the active sort.
      href={(game) => searchHref(props.to, { sort: props.search.sort, game })}
    />
  )
}
