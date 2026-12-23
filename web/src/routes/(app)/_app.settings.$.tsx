import { HomePageInner } from "@/components/routes/home/home-page-inner"
import { t } from "@/i18n"
import type { FeedSearch } from "@/lib/feed-search"
import { usePageTitle } from "@/lib/page-title"

const NO_FILTER: FeedSearch = {}

/**
 * `/settings` and `/settings/*`: a settings address someone arrived at
 * (guard: `requireSignedIn`). Opened from another page, settings keeps that
 * page as the real location and only shows this address (see
 * `settingsOverPage`). Here there is no page underneath, so this route shows
 * the home feed and `_app.tsx` opens the dialog on the page the path names.
 */
export default function SettingsHomePage() {
  // Closing settings lands on `/`, which is titled the same way.
  usePageTitle(() => t("Clips"))
  return <HomePageInner search={NO_FILTER} />
}
