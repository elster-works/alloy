import { HomePageInner } from "@/components/routes/home/home-page-inner"
import { t } from "@/i18n"
import { parseFeedSearch } from "@/lib/feed-search"
import { usePageTitle } from "@/lib/page-title"
import { useRouteSearch } from "@/lib/route-search"

/** `/screenshots`: the home feed, screenshots only. */
export default function ScreenshotsPage() {
  const search = useRouteSearch(parseFeedSearch)
  usePageTitle(() => t("Screenshots"))
  return <HomePageInner screenshots search={search()} />
}
