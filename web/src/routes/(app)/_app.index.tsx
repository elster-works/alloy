import { HomePageInner } from "@/components/routes/home/home-page-inner"
import { t } from "@/i18n"
import { parseFeedSearch } from "@/lib/feed-search"
import { usePageTitle } from "@/lib/page-title"
import { useRouteSearch } from "@/lib/route-search"

/** `/`: the home feed. */
export default function HomePage() {
  const search = useRouteSearch(parseFeedSearch)
  usePageTitle(() => t("Clips"))
  return <HomePageInner search={search()} />
}
