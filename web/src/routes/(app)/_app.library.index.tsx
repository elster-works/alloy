import { LibraryPage } from "@/components/routes/library/library-page"
import { t } from "@/i18n"
import { parseLibrarySearch } from "@/lib/library-search"
import { usePageTitle } from "@/lib/page-title"
import { useRouteSearch } from "@/lib/route-search"

/** `/library`: the signed-in user's uploads (guard: `requireSignedIn`). */
export default function LibraryIndexPage() {
  const search = useRouteSearch(parseLibrarySearch)
  usePageTitle(() => t("Library"))
  return <LibraryPage search={search()} />
}
