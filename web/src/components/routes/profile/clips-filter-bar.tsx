import { useNavigate } from "@solidjs/router"
import { Show } from "solid-js"

import {
  MediaFilterControl,
  SortDropdown,
  type SortDropdownOption,
} from "@/components/clip/toolbar-controls"
import { GameFilterRail } from "@/components/routes/game-filter-rail"
import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import type { MediaFilter } from "@/lib/contracts"
import type { ProfileClipSort } from "@/lib/profile-all-search"
import { searchHref } from "@/lib/route-search"

export type GameOption = {
  slug: string
  name: string
  iconUrl: string | null
  logoUrl: string | null
}

type ClipsFilterBarProps = {
  username: string
  media: MediaFilter
  sort: ProfileClipSort
  gameSlug: string | null
  gameOptions: GameOption[]
}

const SORT_OPTIONS: ReadonlyArray<SortDropdownOption<ProfileClipSort>> = [
  { key: "recent", label: t("Newest") },
  { key: "oldest", label: t("Oldest") },
  { key: "views", label: t("Most viewed") },
]

export function ClipsFilterBar(props: ClipsFilterBarProps) {
  const navigate = useNavigate()
  const href = (
    changes: Partial<Pick<ClipsFilterBarProps, "media" | "sort" | "gameSlug">>,
  ) => {
    const { media, sort, gameSlug } = {
      media: props.media,
      sort: props.sort,
      gameSlug: props.gameSlug,
      ...changes,
    }
    return searchHref(`${userProfileHref(props.username)}/all`, {
      media: media === "all" ? undefined : media,
      sort: sort === "recent" ? undefined : sort,
      game: gameSlug,
    })
  }

  return (
    <>
      <Show when={props.gameOptions.length > 0 || props.gameSlug !== null}>
        <GameFilterRail
          games={props.gameOptions}
          gameKey={(game) => game.slug}
          activeGame={props.gameSlug}
          href={(gameSlug) => href({ gameSlug })}
        />
      </Show>

      <div class="ml-auto flex shrink-0 items-center gap-2">
        <MediaFilterControl
          value={props.media}
          onChange={(media) => navigate(href({ media }))}
        />
        <SortDropdown
          value={props.sort}
          options={SORT_OPTIONS}
          href={(sort) => href({ sort })}
        />
      </div>
    </>
  )
}
