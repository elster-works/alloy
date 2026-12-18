import { message, t } from "@/i18n"
import { signInWithPasskey } from "@/lib/auth-client"
import { useAuthAttempt } from "@/lib/auth-hooks"
import { Button } from "@/ui/components/button"
import { KeyRoundIcon } from "@/ui/icons"

/**
 * Discoverable-credential sign-in. Once the session is stored the login
 * page's guard moves on, honoring `?redirect=`; on the OAuth link page,
 * whose guard lets a signed-in visitor stay, the page switches to the link
 * step instead.
 */
export function PasskeySignIn(props: {
  onReactivationRequired?: () => void
  variant?: "primary" | "secondary"
}) {
  const { pending, run } = useAuthAttempt(
    "passkey sign-in",
    message("Passkey sign-in failed"),
    props,
  )

  return (
    <Button
      type="button"
      variant={props.variant ?? "secondary"}
      size="lg"
      class="w-full gap-3"
      disabled={pending()}
      onClick={() => void run(signInWithPasskey)}
    >
      <KeyRoundIcon class="size-4" />
      <span class="truncate">
        {pending()
          ? t("Waiting for authenticator…")
          : t("Continue with a passkey")}
      </span>
    </Button>
  )
}
