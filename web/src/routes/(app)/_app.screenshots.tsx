import { HomePageInner } from "@/components/routes/home/home-page-inner"
import { parseFeedSearch } from "@/lib/feed-search"
import { useRouteSearch } from "@/lib/route-search"

/** `/screenshots`: the home feed, screenshots only. */
export default function ScreenshotsPage() {
  const search = useRouteSearch(parseFeedSearch)
  return <HomePageInner screenshots search={search()} />
}
