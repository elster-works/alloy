import { GamesPageInner } from "@/components/routes/games/games-page-inner"
import { t } from "@/i18n"
import { usePageTitle } from "@/lib/page-title"

/** `/games`: every game. */
export default function GamesPage() {
  usePageTitle(() => t("Games"))
  return <GamesPageInner />
}
