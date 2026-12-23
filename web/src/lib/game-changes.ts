import { revalidate } from "@solidjs/router"

import type { GameRef } from "@/api/schema.gen"

import { clipListEdits } from "./clip-edits"
import { getClip, getProfileMediaPage, getUserClipsPage } from "./clip-queries"
import { queryPrefix } from "./query-keys"
import { getProfileGamesPage } from "./user-queries"

/**
 * Call after a game was created, edited (its artwork included) or deleted.
 * Mounted clip lists update in place immediately, and cached queries refetch.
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
    queryPrefix.feed,
    queryPrefix.tags,
    getUserClipsPage.key,
    getProfileMediaPage.key,
    getProfileGamesPage.key,
    getClip.key,
  ])
}
