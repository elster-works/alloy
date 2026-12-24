import { HomePageInner } from "@/components/routes/home/home-page-inner"
import { parseFeedSearch } from "@/lib/feed-search"
import { useRouteSearch } from "@/lib/route-search"

/** `/`: the home feed. */
export default function HomePage() {
  const search = useRouteSearch(parseFeedSearch)
  return <HomePageInner search={search()} />
}
