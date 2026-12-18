import { Show } from "solid-js"

import type { PublicAuthConfig } from "@/api/schema.gen"
import { OAuthSignIn } from "@/components/routes/login/oauth-sign-in"
import { t } from "@/i18n"
import { canOidcSignUp, canSignUp } from "@/lib/auth-access"
import { passkeysSupported } from "@/lib/passkey-support"
import { currentSession } from "@/lib/session"
import { Separator } from "@/ui/components/separator"

import { PasskeySignUpForm } from "./passkey-sign-up-form"

/**
 * Presentational sign-up card body. Renders the passkey sign-up form and an
 * optional SSO shortcut when both are open. Shared by `/sign-up` and the admin
 * appearance preview, so it must stay free of redirect/navigation side effects.
 */
export function SignUpForm(props: {
  config: PublicAuthConfig
  passkeySupported: boolean
}) {
  const canPasskeySignUp = () => canSignUp(props.config)
  const showPasskeySignUp = () => canPasskeySignUp() && props.passkeySupported
  const oidcSignUp = () =>
    canOidcSignUp(props.config) ? props.config.oidc : null

  return (
    <>
      <div class="mb-5">
        <h1 class="text-foreground text-xl font-semibold tracking-tight">
          {t("Create your account")}
        </h1>
        <p class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty">
          {t("Pick a username and create a passkey to get started.")}
        </p>
      </div>

      <div class="flex flex-col gap-4">
        <Show when={showPasskeySignUp()}>
          <PasskeySignUpForm />
        </Show>

        <Show when={canPasskeySignUp() && !props.passkeySupported}>
          <p class="text-foreground-muted text-sm leading-relaxed">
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
          {(oidc) => <OAuthSignIn provider={oidc()} variant="secondary" />}
        </Show>
      </div>

      <p class="text-foreground-muted mt-5 text-[13px]">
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
