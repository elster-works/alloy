import { createMemo, type Accessor } from "solid-js"

import type { ClipPage } from "@/api/schema.gen"
import { deferredSearchQuery as query } from "@/components/search/app-search"
import { createClipList, getUserClipsPage } from "@/lib/clip-queries"
import { filterLibraryClips, type LibrarySearch } from "@/lib/library-search"
import { currentUser } from "@/lib/session"

/**
 * The grid and editor walk the same ordered, filtered sequence. Only a
 * sort change requires starting over at the first page.
 *
 * `keepOnFailure` is for the editor, which works without its neighbours: a
 * first page that can't be read keeps the last one, or none, instead of
 * closing the editor over unsaved edits.
 */
export function useLibraryEntries(
  search: Accessor<LibrarySearch>,
  options?: { keepOnFailure: boolean },
) {
  const sort = createMemo(() => search().sort)
  let firstPage: ClipPage = { items: [], nextCursor: null }
  const list = createClipList((cursor) => {
    const page = getUserClipsPage(currentUser()?.username ?? "", sort(), cursor)
    if (cursor !== null || !options?.keepOnFailure) return page
    return page.then(
      (loaded) => (firstPage = loaded),
      () => firstPage,
    )
  })

  const rows = createMemo(() =>
    filterLibraryClips(list.items(), search(), query()),
  )

  return { list, rows, query }
}
