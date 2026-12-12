import { t } from "@/i18n"
import { type ClipRow, getUserClipsPage } from "@/lib/clip-queries"
import { hasDesktopSlot } from "@/lib/desktop"
import { libraryGroupKey, parseLibrarySearch } from "@/lib/library-search"
import { parseSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"

export interface LibraryGroupView {
  key: string
  label: string
  iconUrl: string | null
  totalCount: number
}

export function buildLibraryGroups(uploaded: ClipRow[]): LibraryGroupView[] {
  const map = new Map<string, LibraryGroupView>()
  for (const row of uploaded) {
    const key = libraryGroupKey(row)
    const existing = map.get(key)
    const iconUrl = row.gameRef?.iconUrl ?? row.gameRef?.logoUrl ?? null
    if (existing) {
      existing.totalCount += 1
      existing.iconUrl ??= iconUrl
    } else {
      map.set(key, {
        key,
        label:
          key === "none" ? t("No game") : (row.gameRef?.name ?? row.game ?? ""),
        iconUrl,
        totalCount: 1,
      })
    }
  }

  return [...map.values()].sort((a, b) => {
    // The catch-all no-game chip sinks to the end; the rest rank by volume.
    if (a.key === "none") return 1
    if (b.key === "none") return -1
    return b.totalCount - a.totalCount || a.label.localeCompare(b.label)
  })
}

/**
 * Starts the library's first page for a `/library` URL, for the route's
 * `preload`; the grid reads the same `query`.
 */
export function preloadLibraryPage(locationSearch: string): void {
  const username = currentUser()?.username
  if (!username || hasDesktopSlot("library")) return
  const sort = parseLibrarySearch(parseSearch(locationSearch)).sort
  getUserClipsPage(username, sort, null).catch(() => {
    // The page reads it again and shows the failure.
  })
}
