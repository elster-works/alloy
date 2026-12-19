import { createMemo } from "solid-js"

import {
  FilterChipRail,
  type FilterChipOption,
} from "@/components/clip/filter-chip-rail"
import { t } from "@/i18n"
import { GameIcon } from "@/ui/components/game-icon"

type GameChip = {
  name: string
  iconUrl: string | null
  logoUrl: string | null
}

/**
 * An "All games" chip followed by one chip per game. Each chip links to the
 * page with `game` set to that game's key, or unset for "All games".
 */
export function GameFilterRail<G extends GameChip>(props: {
  games: ReadonlyArray<G>
  /** The value the page's `game` search param uses for this game. */
  gameKey: (game: G) => string
  activeGame: string | null
  href: (game: string | null) => string
}) {
  const options = createMemo<FilterChipOption[]>(() => [
    { key: null, label: t("All games") },
    ...props.games.map((game) => ({
      key: props.gameKey(game),
      label: game.name,
      renderIcon: () => (
        <GameIcon src={game.iconUrl ?? game.logoUrl} name={game.name} />
      ),
    })),
  ])

  return (
    <FilterChipRail
      options={options()}
      activeKey={props.activeGame}
      href={props.href}
    />
  )
}
