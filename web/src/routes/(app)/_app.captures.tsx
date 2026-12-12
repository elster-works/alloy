import { Show } from "solid-js"

import { LocalLibraryPage } from "@/components/routes/library/local/library-page"
import { desktopLibrary } from "@/lib/desktop/active"
import { parseLibrarySearch } from "@/lib/library-search"
import { useRouteSearch } from "@/lib/route-search"

export default function LocalCaptures() {
  const search = useRouteSearch(parseLibrarySearch)
  return (
    <Show when={desktopLibrary()} keyed>
      {(recording) => (
        <LocalLibraryPage recording={recording} search={search()} />
      )}
    </Show>
  )
}
