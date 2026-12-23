import { useBeforeLeave, useNavigate } from "@solidjs/router"
import { createSignal, onSettled, Show } from "solid-js"

import { isApiError } from "@/api/client"
import type { AccountRecovery } from "@/api/schema.gen"
import { PasskeyField, PasskeyForm } from "@/components/auth/passkey-form"
import { SignInReactivationPrompt } from "@/components/auth/reactivate-account-prompt"
import { RecoveryKeyDisplay } from "@/components/auth/recovery-key-display"
import { SystemStep } from "@/components/layout/system-page"
import { message, t } from "@/i18n"
import { recoverAccount } from "@/lib/auth-client"
import { toastAuthAttemptFailure } from "@/lib/auth-flow"
import { holdSignedInRedirect } from "@/lib/auth-guards"
import { AUTH_ERROR_CODES } from "@/lib/contracts"
import { deviceHandoff } from "@/lib/device-authorize"
import { createForm } from "@/lib/form"
import { passkeysSupported } from "@/lib/passkey-support"
import { searchHref, useRouteSearch } from "@/lib/route-search"
import { Button } from "@/ui/components/button"
import { useBeforeUnload } from "@/ui/hooks/use-event-listener"
import { ArrowRightIcon } from "@/ui/icons"

/**
 * `/recover` (guards: signed-out unless showing a recovered key, passkeys
 * on): the way back in after losing every passkey. A username and the
 * account's recovery key create a new passkey and sign in. The key is used
 * up, so the page shows its replacement.
 */
export default function RecoverPage() {
  const navigate = useNavigate()
  // The device sign-in this recovery started from, to return to.
  const handoff = useRouteSearch((search) => deviceHandoff(search.redirect))
  const [recovery, setRecovery] = createSignal<AccountRecovery | null>(null)
  const [reactivationRequired, setReactivationRequired] = createSignal(false)

  // Leaving the page by any way drops the flag, so the guard works again.
  onSettled(() => () => holdSignedInRedirect(false))

  return (
    <Show
      when={recovery()}
      fallback={
        <Show
          when={passkeysSupported()}
          fallback={
            <SystemStep
              title={t("This browser does not support passkeys.")}
              description={t(
                "Getting back in creates a new passkey. Open this page in a browser that supports them.",
              )}
            >
              <BackToSignIn handoff={handoff()} />
            </SystemStep>
          }
        >
          <SystemStep
            title={t("Get back into your account")}
            description={t(
              "Enter your username and recovery key. You'll create a new passkey and be signed in.",
            )}
          >
            <RecoverForm
              onRecovered={setRecovery}
              onReactivationRequired={() => setReactivationRequired(true)}
              handoff={handoff()}
            />
            <SignInReactivationPrompt
              open={reactivationRequired()}
              redirectTo={handoff()}
              onDismiss={() => setReactivationRequired(false)}
            />
          </SystemStep>
        </Show>
      }
    >
      {(result) => (
        <SystemStep
          title={t("Save your new recovery key")}
          description={t(
            "You're signed in with a new passkey. Your old recovery key no longer works.",
          )}
        >
          <div class="flex flex-col gap-6">
            <RecoveryKeyDisplay
              recoveryKey={result().recoveryKey}
              username={result().session.user.username}
            />
            <Button
              type="button"
              variant="primary"
              size="lg"
              class="w-full"
              onClick={() => {
                // Leave first, then let the guard work again.
                navigate(handoff() ?? "/", { replace: true })
                holdSignedInRedirect(false)
              }}
            >
              {t("I've saved it")}
              <ArrowRightIcon />
            </Button>
          </div>
        </SystemStep>
      )}
    </Show>
  )
}

function RecoverForm(props: {
  onRecovered: (recovery: AccountRecovery) => void
  onReactivationRequired: () => void
  handoff?: string
}) {
  const form = createForm({
    defaultValues: { username: "", recoveryKey: "" },
    validators: {
      username: {
        onChange: (value) =>
          value.trim() ? undefined : t("Username can't be empty"),
      },
      recoveryKey: {
        onChange: (value) =>
          value.trim() ? undefined : t("Enter your recovery key"),
      },
    },
    onSubmit: async (values) => {
      // The recovery signs in before it returns the new key; keep the page
      // up through that.
      holdSignedInRedirect(true)
      try {
        // The server ignores case, spaces and hyphens in the key.
        const result = await recoverAccount({
          username: values.username.trim(),
          recoveryKey: values.recoveryKey.trim(),
        })
        props.onRecovered(result)
      } catch (cause) {
        holdSignedInRedirect(false)
        if (isApiError(cause, AUTH_ERROR_CODES.accountReactivationRequired)) {
          props.onReactivationRequired()
          return
        }
        toastAuthAttemptFailure(
          "account recovery",
          message("Account recovery failed"),
          cause,
        )
      }
    },
  })

  // The answer holds the new recovery key. Whoever leaves before it arrives
  // never sees that key, and the old one no longer works.
  useBeforeUnload(() => form.isSubmitting())
  useBeforeLeave((event) => {
    if (form.isSubmitting()) event.preventDefault()
  })

  return (
    <>
      <PasskeyForm form={form} submit={t("Create passkey and sign in")}>
        <PasskeyField form={form} name="username" />
        <PasskeyField
          form={form}
          name="recoveryKey"
          placeholder="XXXX-XXXX-XXXX-XXXX-…"
        />
      </PasskeyForm>
      <div class={form.isSubmitting() ? "invisible" : undefined}>
        <BackToSignIn handoff={props.handoff} />
      </div>
    </>
  )
}

function BackToSignIn(props: { handoff?: string }) {
  return (
    <p class="mt-5 text-[13px]">
      <a
        href={searchHref("/login", { redirect: props.handoff })}
        class="text-foreground-muted hover:text-foreground underline-offset-4 hover:underline"
      >
        {t("Back to sign in")}
      </a>
    </p>
  )
}
