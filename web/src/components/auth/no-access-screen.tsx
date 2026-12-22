import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { SystemStep } from "@/components/layout/system-page"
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
      <SystemStep
        title={t("No access")}
        description={t(
          "You're signed in as @{username}, but this account has no permissions. Ask a server administrator to grant access, then check again.",
          { username: currentUser()?.username ?? "" },
        )}
      >
        <div class="flex flex-col gap-2">
          <Button
            type="button"
            size="lg"
            class="w-full"
            onClick={() => window.location.reload()}
          >
            {t("Check again")}
          </Button>
          <Button
            type="button"
            variant="secondary"
            size="lg"
            class="w-full"
            onClick={openAccount}
          >
            {t("Account settings")}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="lg"
            class="w-full"
            onClick={() => void signOut()}
          >
            {t("Sign out")}
          </Button>
        </div>
      </SystemStep>
    </AuthPageFrame>
  )
}
