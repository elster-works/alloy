import { SignUpPageInner } from "@/components/routes/sign-up/sign-up-page-inner"
import { t } from "@/i18n"
import { deviceHandoff } from "@/lib/device-authorize"
import { usePageTitle } from "@/lib/page-title"
import { publicConfig } from "@/lib/public-config"
import { useRouteSearch } from "@/lib/route-search"

/** `/sign-up` (guards: `redirectSignedIn`, `requireSignUpOpen`). */
export default function SignUpPage() {
  usePageTitle(() => t("Create your account"))
  const handoff = useRouteSearch((search) => deviceHandoff(search.redirect))
  return <SignUpPageInner config={publicConfig()} handoff={handoff()} />
}
