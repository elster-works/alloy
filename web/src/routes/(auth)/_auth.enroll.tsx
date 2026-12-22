import { useLocation, useNavigate } from "@solidjs/router"
import { createMemo, createSignal, Match, Switch } from "solid-js"

import { api, isApiError } from "@/api/client"
import type { PasskeyLinkTarget } from "@/api/schema.gen"
import { SignInReactivationPrompt } from "@/components/auth/reactivate-account-prompt"
import { SystemStep } from "@/components/layout/system-page"
import { PasskeySignUpForm } from "@/components/routes/sign-up/passkey-sign-up-form"
import { message, t } from "@/i18n"
import { enrollPasskey } from "@/lib/auth-client"
import { useAuthAttempt } from "@/lib/auth-hooks"
import { passkeysSupported } from "@/lib/passkey-support"
import { Button } from "@/ui/components/button"
import { KeyRoundIcon } from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"

/** What the link is for; null when it doesn't work (unknown, used, expired). */
async function resolveLink(token: string): Promise<PasskeyLinkTarget | null> {
  try {
    return await api.resolvePasskeyLink({ body: { token } })
  } catch (cause) {
    if (isApiError(cause, "not_found")) return null
    throw cause
  }
}

/**
 * `/enroll#<token>`: the page behind a passkey link from an admin. An invite
 * makes a new account: the holder picks a username and creates its passkey.
 * A link for an account adds a passkey to it. Either way the holder ends up
 * signed in. The token is the URL fragment, so it never reaches a proxy or
 * access log.
 */
export default function EnrollPage() {
  const location = useLocation()
  const token = createMemo(() => location.hash.replace(/^#/, ""))
  // Resolved once per token: using the link up doesn't ask again, so the
  // page doesn't turn into "expired" on the way out.
  const target = createMemo(() => (token() ? resolveLink(token()) : null))

  return (
    <Switch>
      <Match when={target() === null}>
        <SystemStep
          title={t("This link doesn't work anymore")}
          description={t(
            "It has expired or was already used. Ask an admin for a new one.",
          )}
        >
          <a
            href="/login"
            class={buttonVariants({
              variant: "secondary",
              size: "lg",
              class: "w-full",
            })}
          >
            {t("Sign in")}
          </a>
        </SystemStep>
      </Match>
      <Match when={!passkeysSupported()}>
        <SystemStep
          title={t("This browser does not support passkeys.")}
          description={t("Open the link in a browser that does.")}
        />
      </Match>
      <Match when={target()?.username === null}>
        <SystemStep
          title={t("Create your account")}
          description={t(
            "You've been invited. Pick a username and create a passkey to sign in with.",
          )}
        >
          <PasskeySignUpForm invite={token()} />
        </SystemStep>
      </Match>
      <Match when={target()?.username}>
        {(username) => (
          <SystemStep
            title={t("Add a passkey")}
            description={t(
              "This link signs you in as {username}. Create a passkey now, and sign in with it from then on.",
              { username: username() },
            )}
          >
            <EnrollButton token={token()} />
          </SystemStep>
        )}
      </Match>
    </Switch>
  )
}

function EnrollButton(props: { token: string }) {
  const navigate = useNavigate()
  const [reactivationRequired, setReactivationRequired] = createSignal(false)
  const { pending, run } = useAuthAttempt(
    "passkey link",
    message("Couldn't register passkey"),
    {
      // The passkey was added even if the account still needs reactivation.
      onReactivationRequired: () => setReactivationRequired(true),
    },
  )
  async function enroll() {
    await enrollPasskey(props.token)
    navigate("/")
  }

  return (
    <>
      <Button
        type="button"
        variant="primary"
        size="lg"
        class="w-full"
        disabled={pending()}
        onClick={() => void run(enroll)}
      >
        <KeyRoundIcon class="size-4" />
        {pending() ? t("Waiting for authenticator…") : t("Create passkey")}
      </Button>
      <SignInReactivationPrompt
        open={reactivationRequired()}
        onDismiss={() => setReactivationRequired(false)}
      />
    </>
  )
}
