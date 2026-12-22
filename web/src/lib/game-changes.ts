import { revalidate } from "@solidjs/router"

import type { GameRef } from "@/api/schema.gen"

import { clipListEdits } from "./clip-edits"
import { getClip } from "./clip-queries"
import { getFeedChips, getMoreClips } from "./feed-queries"
import { queryPrefix } from "./query-keys"
import { getTagSummary } from "./tag-queries"
import { getProfileGamesPage } from "./user-queries"

/**
 * Call after a game was created, edited (its artwork included) or deleted.
 * Clips carry their game's name, slug and artwork, so pass the edited game:
 * clip lists take it in place and keep their scroll position. Every other
 * read that shows games is fetched again.
 */
export function publishGameChange(edited?: GameRef | null): void {
  if (edited) {
    clipListEdits.emit({
      update: (clip) =>
        clip.gameRef?.id === edited.id ? { gameRef: edited } : null,
    })
  }
  revalidate([
    queryPrefix.games,
    queryPrefix.search,
    getFeedChips.key,
    getMoreClips.key,
    getTagSummary.key,
    getProfileGamesPage.key,
    getClip.key,
  ])
}
