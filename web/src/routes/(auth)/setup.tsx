import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, Match, Show, Switch } from "solid-js"

import { api } from "@/api/client"
import type { SetupStatus } from "@/api/schema.gen"
import { OAuthSignIn } from "@/components/routes/login/oauth-sign-in"
import { PasskeySignUpForm } from "@/components/routes/sign-up/passkey-sign-up-form"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { publicConfig } from "@/lib/public-config"
import { Button } from "@/ui/components/button"
import { Field, FieldLabel } from "@/ui/components/field"
import { FunkbildLogo } from "@/ui/components/funkbild-logo"
import { Input } from "@/ui/components/input"
import { Spinner } from "@/ui/components/spinner"

/**
 * `/setup` (guard: `requireSetupPending`): first-run setup, outside the
 * `(auth)` frame. Whether this browser still has to present the setup token
 * is its own answer, so it comes from its own request.
 */
export default function SetupPage() {
  // A verified token answers with the new state; it replaces the first read.
  const [verified, setVerified] = createSignal<SetupStatus | null>(null)
  const fetched = createMemo(() => api.getSetupStatus())
  const status = () => verified() ?? fetched()

  return (
    <div class="bg-background text-foreground relative min-h-screen w-full">
      <header class="absolute top-8 left-6 z-10 flex items-center sm:left-10">
        <a href="/" class="inline-flex items-center">
          <FunkbildLogo showText size={36} />
        </a>
      </header>

      <main class="relative flex min-h-screen items-center justify-center px-6 py-24 sm:px-10">
        <Switch
          fallback={
            <AdminAccountStep
              description={t(
                "No sign-in method is available. Turn on passkeys, or configure single sign-on with the FUNKBILD_OIDC_* variables, then reload this page.",
              )}
            />
          }
        >
          <Match when={status().tokenRequired}>
            <VerifyTokenStep onVerified={setVerified} />
          </Match>
          <Match when={status().mode === "oidc" && publicConfig().oidc}>
            {(oidc) => (
              // The provider names the admin, so this step asks for no setup
              // token: only an identity whose role claim says admin gets in.
              <AdminAccountStep
                description={t(
                  "Sign in with {provider} as an account whose {claim} claim includes admin. That account becomes the admin here.",
                  {
                    provider: oidc().displayName,
                    claim: status().groupsClaim ?? "",
                  },
                )}
              >
                <OAuthSignIn provider={oidc()} redirectTo="/setup" />
              </AdminAccountStep>
            )}
          </Match>
          <Match when={status().mode === "passkey"}>
            <AdminAccountStep
              description={t(
                "This first account will be assigned the admin role.",
              )}
            >
              <PasskeySignUpForm welcome={false} />
            </AdminAccountStep>
          </Match>
        </Switch>
      </main>
    </div>
  )
}

/**
 * The first account becomes the admin, so the browser proves it belongs to
 * whoever runs the server first.
 */
function VerifyTokenStep(props: { onVerified: (status: SetupStatus) => void }) {
  const [token, setToken] = createSignal("")
  const [pending, setPending] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)

  async function verify(value: string) {
    setPending(true)
    setError(null)
    try {
      props.onVerified(await api.verifySetupToken({ body: { token: value } }))
    } catch (cause) {
      setError(errorMessage(cause, t("Couldn't verify the setup token")))
    } finally {
      setPending(false)
    }
  }

  return (
    <div class="w-full max-w-sm">
      <div class="mb-8 space-y-1.5">
        <h2 class="text-foreground text-2xl font-semibold">
          {t("Verify that you run this server")}
        </h2>
        <p class="text-foreground-muted text-sm">
          {t(
            "The first account becomes the admin. Enter the setup token from the server log, or the value of FUNKBILD_SETUP_TOKEN if you set one.",
          )}
        </p>
      </div>

      <form
        class="flex flex-col gap-5"
        onSubmit={(event) => {
          event.preventDefault()
          const value = token().trim()
          if (value && !pending()) void verify(value)
        }}
      >
        <Field>
          <FieldLabel for="setup-token" required>
            {t("Setup token")}
          </FieldLabel>
          <Input
            id="setup-token"
            value={token()}
            onInput={(event) => setToken(event.currentTarget.value)}
            autocomplete="off"
            autocapitalize="none"
            autocorrect="off"
            spellcheck={false}
            aria-invalid={error() ? "true" : undefined}
            aria-describedby={error() ? "setup-token-error" : undefined}
            disabled={pending()}
            class="font-mono"
          />
          <Show when={error()}>
            {(message) => (
              <p
                id="setup-token-error"
                role="alert"
                class="text-destructive text-sm"
              >
                {message()}
              </p>
            )}
          </Show>
        </Field>
        <Button
          type="submit"
          variant="primary"
          size="lg"
          disabled={!token().trim() || pending()}
        >
          <Show when={pending()}>
            <Spinner class="size-4" />
          </Show>
          {t("Continue")}
        </Button>
      </form>
    </div>
  )
}

function AdminAccountStep(props: {
  description: string
  children?: JSX.Element
}) {
  return (
    <div class="w-full max-w-sm">
      <div class="mb-8 space-y-1.5">
        <h2 class="text-foreground text-2xl font-semibold">
          {t("Create the admin account")}
        </h2>
        <p class="text-foreground-muted text-sm">{props.description}</p>
      </div>
      {props.children}
    </div>
  )
}
