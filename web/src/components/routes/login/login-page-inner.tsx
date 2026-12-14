import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import type { PublicAuthConfig } from "@/api/schema.gen"
import { SignInReactivationPrompt } from "@/components/auth/reactivate-account-prompt"
import { t } from "@/i18n"
import { canSignUp } from "@/lib/auth-access"
import { passkeysSupported } from "@/lib/passkey-support"
import { currentSession } from "@/lib/session"

import { OAuthSignIn } from "./oauth-sign-in"
import { PasskeySignIn } from "./passkey-sign-in"

interface LoginPageInnerProps {
  config: PublicAuthConfig
  redirectTo?: string
  reactivate?: boolean
}

/**
 * Presentational sign-in card body. Renders the configured sign-in methods.
 * Shared by the real login page and the admin login-appearance preview, so it
 * must stay free of redirect/navigation side effects.
 */
export function LoginForm(props: {
  config: PublicAuthConfig
  passkeySupported: boolean
  redirectTo?: string
  onReactivationRequired?: () => void
  /** Shown between the heading and the sign-in methods. */
  notice?: JSX.Element
  /** Replaces the sign-up prompt below the sign-in methods. */
  footer?: JSX.Element
}) {
  const showPasskeySignIn = () =>
    props.config.passkeyEnabled && props.passkeySupported

  return (
    <>
      <div class="mb-8 space-y-1.5">
        <h2 class="text-foreground text-2xl font-semibold tracking-[-0.02em]">
          {t("Sign in")}
        </h2>
      </div>

      {props.notice}

      <div class="flex flex-col gap-3">
        <Show when={showPasskeySignIn()}>
          <PasskeySignIn
            onReactivationRequired={props.onReactivationRequired}
          />
        </Show>
        <Show when={props.config.oidc}>
          {(oidc) => (
            <OAuthSignIn provider={oidc()} redirectTo={props.redirectTo} />
          )}
        </Show>
      </div>

      <Show when={showPasskeySignIn()}>
        <p class="mt-3 text-center text-sm">
          <a
            href="/recover"
            class="text-foreground-muted hover:text-foreground underline-offset-4 hover:underline"
          >
            {t("Lost your passkey?")}
          </a>
        </p>
      </Show>

      <Show when={props.config.passkeyEnabled && !props.passkeySupported}>
        <p class="text-foreground-muted mt-4 text-sm">
          {t(
            "Passkey sign-in is enabled, but this browser does not support passkeys.",
          )}
        </p>
      </Show>

      <Show when={props.footer === undefined} fallback={props.footer}>
        <Show when={canSignUp(props.config)}>
          <p class="text-foreground-muted mt-6 text-center text-sm">
            {t("Don't have an account?")}{" "}
            <a
              href="/sign-up"
              class="text-foreground hover:text-accent font-medium underline-offset-4 hover:underline"
            >
              {t("Create one")}
            </a>
          </p>
        </Show>
      </Show>
    </>
  )
}

export function LoginPageInner(props: LoginPageInnerProps) {
  const [reactivationRequired, setReactivationRequired] = createSignal(
    () => props.reactivate ?? false,
  )

  return (
    <Show when={!currentSession()}>
      <LoginForm
        config={props.config}
        passkeySupported={passkeysSupported()}
        redirectTo={props.redirectTo}
        onReactivationRequired={() => setReactivationRequired(true)}
      />
      <SignInReactivationPrompt
        open={reactivationRequired()}
        redirectTo={props.redirectTo}
        onDismiss={() => setReactivationRequired(false)}
      />
    </Show>
  )
}
