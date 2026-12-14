import { Show } from "solid-js"

import type { PublicAuthConfig } from "@/api/schema.gen"
import { OAuthSignIn } from "@/components/routes/login/oauth-sign-in"
import { t } from "@/i18n"
import { canOidcSignUp } from "@/lib/auth-access"
import { passkeysSupported } from "@/lib/passkey-support"
import { currentSession } from "@/lib/session"
import { Separator } from "@/ui/components/separator"

import { PasskeySignUpForm } from "./passkey-sign-up-form"

/**
 * Presentational sign-up card body. Renders the configured sign-up methods.
 * Shared by the real sign-up page and the admin login-appearance preview, so it
 * must stay free of redirect/navigation side effects.
 */
export function SignUpForm(props: {
  config: PublicAuthConfig
  passkeySupported: boolean
}) {
  const canPasskeySignUp = () =>
    props.config.openRegistrations && props.config.passkeyEnabled
  const showPasskeySignUp = () => canPasskeySignUp() && props.passkeySupported
  const oidcSignUp = () =>
    canOidcSignUp(props.config) ? props.config.oidc : null

  return (
    <>
      <div class="mb-8 space-y-1.5">
        <h2 class="text-foreground text-2xl font-semibold tracking-[-0.02em]">
          {t("Create your account")}
        </h2>
      </div>

      <div class="flex flex-col gap-5">
        <Show when={showPasskeySignUp()}>
          <div class="flex flex-col gap-3">
            <PasskeySignUpForm />
          </div>
        </Show>

        <Show when={canPasskeySignUp() && !props.passkeySupported}>
          <p class="text-foreground-muted text-sm">
            {t(
              "Passkey sign-up is enabled, but this browser does not support passkeys.",
            )}
          </p>
        </Show>

        <Show when={showPasskeySignUp() && oidcSignUp() !== null}>
          <div class="flex items-center gap-3">
            <Separator class="flex-1" />
            <span class="text-foreground-muted text-xs font-medium tracking-wider uppercase">
              {t("or")}
            </span>
            <Separator class="flex-1" />
          </div>
        </Show>

        <Show when={oidcSignUp()}>
          {(oidc) => (
            <div class="flex flex-col gap-3">
              <OAuthSignIn provider={oidc()} />
            </div>
          )}
        </Show>
      </div>

      <p class="text-foreground-muted mt-6 text-sm">
        {t("Already have an account?")}{" "}
        <a
          href="/login"
          class="text-foreground hover:text-accent font-medium underline-offset-4 hover:underline"
        >
          {t("Sign in")}
        </a>
      </p>
    </>
  )
}

export function SignUpPageInner(props: { config: PublicAuthConfig }) {
  return (
    <Show when={!currentSession()}>
      <SignUpForm
        config={props.config}
        passkeySupported={passkeysSupported()}
      />
    </Show>
  )
}
