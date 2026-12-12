import { DesktopReplacement } from "@/components/layout/desktop-replacement"
import { LibraryPage } from "@/components/routes/library/library-page"
import { parseLibrarySearch } from "@/lib/library-search"
import { useRouteSearch } from "@/lib/route-search"

/** `/library`: the signed-in user's uploads (guard: `requireSignedIn`). */
export default function LibraryIndexPage() {
  const search = useRouteSearch(parseLibrarySearch)
  return (
    <DesktopReplacement name="library">
      <LibraryPage search={search()} />
    </DesktopReplacement>
  )
}
