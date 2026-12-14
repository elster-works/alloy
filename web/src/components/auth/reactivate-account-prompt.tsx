import { useNavigate } from "@solidjs/router"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { reactivateAccount } from "@/lib/auth-client"
import { signOut } from "@/lib/auth-flow"
import { errorMessage } from "@/lib/error-message"
import { currentUser, loadSession } from "@/lib/session"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/ui/components/alert-dialog"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { CircleAlertIcon } from "@/ui/icons"

/**
 * For a session that is still signed in to an account its owner disabled
 * (another tab, an old session): reactivate it, or sign out. Mounted once
 * beside every page.
 */
export function ReactivateAccountPrompt() {
  const navigate = useNavigate()

  return (
    <Show when={currentUser()?.disabledAt}>
      <AccountReactivationDialog
        open
        reactivate={async () => {
          await api.reactivateMe()
          await loadSession()
        }}
        signOut={() => signOut(() => navigate("/login", { replace: true }))}
      />
    </Show>
  )
}

/**
 * Offered when a sign-in answers `account_reactivation_required`: the server
 * holds a short-lived reactivation cookie, and reactivating finishes the
 * sign-in.
 */
export function SignInReactivationPrompt(props: {
  open: boolean
  redirectTo?: string
  onDismiss: () => void
}) {
  const navigate = useNavigate()

  return (
    <AccountReactivationDialog
      open={props.open}
      onDismiss={() => props.onDismiss()}
      reactivate={async () => {
        await reactivateAccount()
        navigate(props.redirectTo ?? "/", { replace: true })
      }}
    />
  )
}

type DialogAction = "reactivate" | "sign-out"

/**
 * Offers reactivation plus one way out: `onDismiss` while signing in, or
 * `signOut` for a session that is already disabled and cannot just close it.
 */
function AccountReactivationDialog(props: {
  open: boolean
  onDismiss?: () => void
  reactivate: () => Promise<void>
  signOut?: () => Promise<void>
}) {
  // One pending slot for both buttons, so either action locks the other out.
  const [pending, setPending] = createSignal<DialogAction | null>(null)
  const [error, setError] = createSignal<{
    action: DialogAction
    message: string
  } | null>(null)

  async function run(
    action: DialogAction,
    task: () => Promise<void>,
    fallback: string,
  ) {
    if (pending()) return
    setPending(action)
    setError(null)
    try {
      await task()
    } catch (cause) {
      setError({ action, message: errorMessage(cause, fallback) })
    } finally {
      setPending(null)
    }
  }

  return (
    <AlertDialog
      open={props.open}
      onOpenChange={(next) => {
        if (!next) props.onDismiss?.()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t("Reactivate your account?")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t(
              "Your profile and clips are hidden while your account is disabled.",
            )}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <Show when={error()}>
          {(current) => (
            <Callout tone="destructive">
              <CircleAlertIcon />
              <span>{current().message}</span>
            </Callout>
          )}
        </Show>
        <AlertDialogFooter
          class={props.onDismiss || props.signOut ? undefined : "grid-cols-1"}
        >
          <Show
            when={props.onDismiss}
            fallback={
              <Show when={props.signOut}>
                {(signOut) => (
                  <Button
                    variant="outline"
                    disabled={pending() !== null}
                    onClick={() =>
                      void run("sign-out", signOut(), t("Couldn't sign out"))
                    }
                  >
                    {pending() === "sign-out"
                      ? t("Signing out…")
                      : t("Sign out")}
                  </Button>
                )}
              </Show>
            }
          >
            <AlertDialogCancel disabled={pending() !== null}>
              {t("Cancel")}
            </AlertDialogCancel>
          </Show>
          <AlertDialogAction
            onClick={() =>
              void run(
                "reactivate",
                props.reactivate,
                t("Couldn't reactivate account"),
              )
            }
            disabled={pending() !== null}
          >
            {pending() === "reactivate"
              ? t("Reactivating…")
              : error()?.action === "reactivate"
                ? t("Try again")
                : t("Reactivate account")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
