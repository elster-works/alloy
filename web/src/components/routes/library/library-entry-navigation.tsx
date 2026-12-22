import { useNavigate } from "@solidjs/router"
import { createEffect, createMemo, Show, type Accessor } from "solid-js"

import { ownsKeyboardInput } from "@/components/video/video-keyboard"
import { t } from "@/i18n"
import { type ClipRow, warmClipDetailCache } from "@/lib/clip-queries"
import {
  librarySearchHref,
  type LibrarySearch,
  parseLibrarySearch,
} from "@/lib/library-search"
import { useRouteSearch } from "@/lib/route-search"
import { Button } from "@/ui/components/button"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { useLibraryEntries } from "./library-entries"

/**
 * The library grid's filters, carried into the editor routes through the URL
 * so prev/next and "back" mirror the grid the item was opened from.
 */
export function useLibrarySearch(): Accessor<LibrarySearch> {
  return useRouteSearch(parseLibrarySearch)
}

/** The editor route of a library clip, keeping the grid's filters. */
export function libraryClipHref(clipId: string, search: LibrarySearch): string {
  return librarySearchHref(
    `/library/clips/${encodeURIComponent(clipId)}`,
    search,
  )
}

/**
 * The clips before and after `clipId` in the grid it was opened from. Reads
 * the library's paged list, so read the result under a `<Loading>`.
 */
export function useLibraryEntryNavigation(clipId: Accessor<string>) {
  const navigate = useNavigate()
  const search = useLibrarySearch()
  const { list, rows: entries } = useLibraryEntries(search, {
    keepOnFailure: true,
  })
  const index = createMemo(() =>
    entries().findIndex((row) => row.id === clipId()),
  )
  // Load the next page when the current clip is the last loaded entry (so
  // "next" can reach past it) or isn't loaded yet (opened from a deep link).
  // A current clip that is already loaded but hidden by the grid's filters
  // has no neighbours to reach, so the remaining pages are not walked for it.
  const needsNextPage = createMemo(() => {
    if (
      !list.hasMore() ||
      list.refreshing() ||
      list.loadingMore() ||
      list.loadMoreError()
    ) {
      return false
    }
    const at = index()
    if (at >= 0) return at === entries().length - 1
    return !list.items().some((row) => row.id === clipId())
  })
  createEffect(needsNextPage, (needed) => {
    // Read the current cursor and filters after Solid commits this frame.
    if (needed)
      queueMicrotask(() => {
        if (needsNextPage()) void list.loadMore()
      })
  })

  const gridHref = () => librarySearchHref("/library", search())
  const moveTo = (row: ClipRow) => {
    warmClipDetailCache(row)
    navigate(libraryClipHref(row.id, search()), { replace: true })
  }

  // The router checks the leave guard synchronously. Only Cancel and a
  // successful deletion discard edits without asking, and only in this editor.
  let leaving = false
  function leave(go: () => void) {
    leaving = true
    try {
      go()
    } finally {
      leaving = false
    }
  }

  const neighbor = (offset: -1 | 1) =>
    createMemo(() => {
      const at = index()
      return at < 0 ? null : (entries()[at + offset] ?? null)
    })
  return {
    prev: neighbor(-1),
    next: neighbor(1),
    moveTo,
    gridHref,
    leaving: () => leaving,
    cancel: () => leave(() => navigate(gridHref())),
    afterDelete: (row: ClipRow | null) =>
      leave(() => {
        if (row) moveTo(row)
        else navigate(gridHref(), { replace: true })
      }),
  }
}
export type LibraryNavigation = ReturnType<typeof useLibraryEntryNavigation>

export function LibraryEntryButtons(props: {
  navigation: LibraryNavigation
  inline?: boolean
}) {
  const button = (side: "left" | "right") => {
    const label =
      side === "left" ? t("Previous library item") : t("Next library item")
    const target = () =>
      side === "left" ? props.navigation.prev() : props.navigation.next()
    return (
      <Show when={props.inline || target()}>
        <Button
          variant={props.inline ? "secondary" : "ghost"}
          size="icon"
          disabled={!target()}
          aria-label={label}
          title={label}
          class={
            props.inline
              ? "size-9"
              : cn(
                  "absolute top-1/2 z-40 h-12 w-12 -translate-y-1/2 rounded-none border-transparent bg-transparent text-white/70 shadow-none drop-shadow-[0_1px_4px_rgba(0,0,0,0.95)] hover:border-transparent hover:bg-transparent hover:text-white hover:shadow-none hover:drop-shadow-[0_1px_4px_rgba(0,0,0,0.95)] [&_svg]:!size-8 [&_svg]:stroke-[2.5]",
                  side === "left" ? "left-2" : "right-2",
                )
          }
          onClick={() => {
            const row = target()
            if (row) props.navigation.moveTo(row)
          }}
        >
          {side === "left" ? <ChevronLeftIcon /> : <ChevronRightIcon />}
        </Button>
      </Show>
    )
  }
  return (
    <>
      {button("left")}
      {button("right")}
    </>
  )
}

export function useLibraryEditorShortcuts(options: {
  navigation: LibraryNavigation
  /**
   * Leaving shortcuts are ignored while true, so a stray key doesn't open the
   * unsaved-edits prompt.
   */
  hasUnsavedEdits: Accessor<boolean>
  onDelete: () => void
  togglePlayback: () => void
}) {
  useEventListener(window, "keydown", (event) => {
    if (event.defaultPrevented || isEditableTarget(event)) return
    if (event.key === " ") {
      event.preventDefault()
      options.togglePlayback()
      return
    }
    if (options.hasUnsavedEdits()) return
    if (event.key === "Delete") {
      event.preventDefault()
      options.onDelete()
      return
    }
    const target =
      event.key === "ArrowLeft"
        ? options.navigation.prev()
        : event.key === "ArrowRight"
          ? options.navigation.next()
          : null
    if (target) {
      event.preventDefault()
      options.navigation.moveTo(target)
    }
  })
}

function isEditableTarget(event: KeyboardEvent): boolean {
  const target = event.target
  return (
    target instanceof HTMLElement &&
    (ownsKeyboardInput(target) ||
      target.matches("button") ||
      target.closest('[role="dialog"]') !== null)
  )
}
