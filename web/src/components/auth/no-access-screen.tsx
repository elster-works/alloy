import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { t } from "@/i18n"
import { useSignOut } from "@/lib/auth-flow"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import { useOpenSettings } from "@/lib/use-open-settings"
import { Button } from "@/ui/components/button"

export function NoAccessScreen() {
  const openAccount = useOpenSettings("account")
  const signOut = useSignOut()

  return (
    <AuthPageFrame splash={publicConfig().loginSplash}>
      <main>
        <h1 class="text-foreground mb-2 text-2xl font-semibold tracking-tight">
          {t("No access")}
        </h1>
        <p class="text-foreground-muted mb-6 text-sm leading-relaxed break-words">
          {t(
            "You're signed in as @{username}, but this account has no permissions. Ask a server administrator to grant access, then check again.",
            { username: currentUser()?.username ?? "" },
          )}
        </p>
        <div class="flex flex-col gap-2">
          <Button type="button" onClick={() => window.location.reload()}>
            {t("Check again")}
          </Button>
          <Button type="button" variant="secondary" onClick={openAccount}>
            {t("Account settings")}
          </Button>
          <Button type="button" variant="ghost" onClick={() => void signOut()}>
            {t("Sign out")}
          </Button>
        </div>
      </main>
    </AuthPageFrame>
  )
}
