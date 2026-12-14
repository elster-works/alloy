import { createMemo, type Accessor } from "solid-js"

import { deferredSearchQuery as query } from "@/components/search/app-search"
import { createClipList, getUserClipsPage } from "@/lib/clip-queries"
import { filterLibraryClips, type LibrarySearch } from "@/lib/library-search"
import { currentUser } from "@/lib/session"

/** The grid and editor walk the same ordered, filtered sequence. Only a
 * sort change requires starting over at the first page. */
export function useLibraryEntries(search: Accessor<LibrarySearch>) {
  const sort = createMemo(() => search().sort)
  const list = createClipList((cursor) =>
    getUserClipsPage(currentUser()?.username ?? "", sort(), cursor),
  )

  const rows = createMemo(() =>
    filterLibraryClips(list.items(), search(), query()),
  )

  return { list, rows, query }
}
