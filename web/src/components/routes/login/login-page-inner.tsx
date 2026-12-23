import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import type { PublicAuthConfig } from "@/api/schema.gen"
import { SignInReactivationPrompt } from "@/components/auth/reactivate-account-prompt"
import { t } from "@/i18n"
import { canOidcSignUp, canSignUp } from "@/lib/auth-access"
import { deviceHandoff } from "@/lib/device-authorize"
import { passkeysSupported } from "@/lib/passkey-support"
import { searchHref } from "@/lib/route-search"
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
  /** Replaces the sign-up and recovery links below the sign-in methods. */
  footer?: JSX.Element
}) {
  const showPasskeySignIn = () =>
    props.config.passkeyEnabled && props.passkeySupported

  const subtitle = () => {
    const oidc = props.config.oidc
    if (!props.config.passkeyEnabled && oidc) {
      return canOidcSignUp(props.config)
        ? t("Sign in or create an account with {provider}.", {
            provider: oidc.displayName,
          })
        : t("Sign in with {provider} to continue.", {
            provider: oidc.displayName,
          })
    }
    return t("Sign in to your account to continue.")
  }

  const otherPage = (path: string) =>
    searchHref(path, { redirect: deviceHandoff(props.redirectTo) })

  const showDefaultFooter = () =>
    props.footer === undefined &&
    (canSignUp(props.config) || showPasskeySignIn())

  return (
    <>
      <div class="mb-5">
        <h1 class="text-foreground text-xl font-semibold tracking-tight">
          {t("Sign in")}
        </h1>
        <p class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty">
          {subtitle()}
        </p>
      </div>

      {props.notice}

      <div class="flex flex-col gap-2">
        <Show when={showPasskeySignIn()}>
          <PasskeySignIn
            variant="primary"
            onReactivationRequired={props.onReactivationRequired}
          />
        </Show>
        <Show when={props.config.oidc}>
          {(oidc) => (
            <OAuthSignIn
              provider={oidc()}
              redirectTo={props.redirectTo}
              variant={showPasskeySignIn() ? "secondary" : "primary"}
            />
          )}
        </Show>
      </div>

      <Show when={props.config.passkeyEnabled && !props.passkeySupported}>
        <p class="text-foreground-muted mt-4 text-sm leading-relaxed">
          {t(
            "Passkey sign-in is enabled, but this browser does not support passkeys.",
          )}
        </p>
      </Show>

      <Show when={props.footer}>
        {(footer) => <div class="mt-5 text-[13px]">{footer()}</div>}
      </Show>

      <Show when={showDefaultFooter()}>
        <div class="mt-5 flex flex-wrap items-center justify-between gap-x-4 gap-y-1 text-[13px]">
          <Show when={canSignUp(props.config)}>
            <a
              href={otherPage("/sign-up")}
              class="text-foreground hover:text-accent font-medium underline-offset-4 hover:underline"
            >
              {t("Create account")}
            </a>
          </Show>
          <Show when={showPasskeySignIn()}>
            <a
              href={otherPage("/recover")}
              class="text-foreground-muted hover:text-foreground underline-offset-4 hover:underline"
            >
              {t("Lost your passkey?")}
            </a>
          </Show>
        </div>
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
