import type { PublicOidcConfig } from "@/api/schema.gen"
import { OAuthButton } from "@/components/auth/oauth-button"
import { message, t } from "@/i18n"
import { startOAuthSignIn } from "@/lib/auth-client"
import { useAuthAttempt } from "@/lib/auth-hooks"

export function OAuthSignIn(props: {
  provider: PublicOidcConfig
  /** Same-origin return target after sign-in. */
  redirectTo?: string
}) {
  const { pending, run } = useAuthAttempt(
    "OAuth sign-in",
    message("OAuth sign-in failed"),
  )
  const signIn = () => startOAuthSignIn(props.redirectTo ?? "/")

  return (
    <OAuthButton
      displayName={props.provider.displayName}
      pendingLabel={pending() ? t("Redirecting…") : undefined}
      class="w-full"
      disabled={pending()}
      onClick={() => void run(signIn)}
    />
  )
}
