import { query, revalidate } from "@solidjs/router"
import { createSignal } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminGame,
  AdminGameArtworkList,
  AdminGameAssetRole,
} from "@/api/schema.gen"
import { t } from "@/i18n"
import { publishGameChange } from "@/lib/game-changes"

export type AdminGameRow = AdminGame
export type GameAssetRole = AdminGameAssetRole

// The editor's tab order, cover first; the API lists the same roles in a
// different order.
export const GAME_ASSET_ROLES: GameAssetRole[] = [
  "grid",
  "hero",
  "logo",
  "icon",
]

export const GAME_ASSET_FIELDS = {
  grid: { label: t("Cover"), description: t("Vertical box art") },
  hero: { label: t("Banner"), description: t("Wide page header") },
  logo: { label: t("Logo"), description: t("Transparent wordmark") },
  icon: { label: t("Icon"), description: t("Square app tile") },
} satisfies Record<GameAssetRole, { label: string; description: string }>

export const GAME_ASSET_URL = {
  grid: "gridUrl",
  hero: "heroUrl",
  logo: "logoUrl",
  icon: "iconUrl",
} as const satisfies Record<GameAssetRole, keyof AdminGameRow>

/** Every game, custom ones first (the list never pages). */
export const getAdminGames = query(
  async (): Promise<AdminGameRow[]> => (await api.listAdminGames()).items,
  "adminGames",
)

/** SteamGridDB's artwork candidates for one slot of a game. */
export const getAdminGameArtwork = query(
  (gameId: string, role: GameAssetRole): Promise<AdminGameArtworkList> =>
    api.listAdminGameArtwork({ path: { gameId }, query: { role } }),
  "adminGameArtwork",
)

// Games created while the list is open, newest first. The list puts them at
// the top, where the admin just added them, instead of letting the refetch
// file them away alphabetically.
const [createdGameIds, setCreatedGameIds] = createSignal<string[]>([])

export function markAdminGameCreated(gameId: string): void {
  setCreatedGameIds((ids) => [gameId, ...ids.filter((id) => id !== gameId)])
}

export function forgetCreatedAdminGames(): void {
  setCreatedGameIds([])
}

/** `games` with the ones created in this visit first, newest at the top. */
export function newGamesFirst(games: AdminGameRow[]): AdminGameRow[] {
  const ids = createdGameIds()
  if (ids.length === 0) return games
  const created = ids.flatMap(
    (id) => games.find((game) => game.id === id) ?? [],
  )
  return [...created, ...games.filter((game) => !ids.includes(game.id))]
}

/**
 * Refreshes the admin list and everything outside the admin pages that shows
 * games, after one was created, edited (pass its new state) or deleted.
 */
export function invalidateAdminGames(edited?: AdminGameRow | null): void {
  revalidate(getAdminGames.key)
  publishGameChange(edited)
}

export function dateInputValue(releaseDate: string | null): string {
  if (!releaseDate) return ""
  const date = new Date(releaseDate)
  return Number.isNaN(date.getTime()) ? "" : date.toISOString().slice(0, 10)
}

export function releaseDatePayload(value: string): string | null {
  if (!value) return null
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? null : date.toISOString()
}
