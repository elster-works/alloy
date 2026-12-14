import { useLocation, useNavigate } from "@solidjs/router"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { PublicAuthConfig, PublicOidcConfig } from "@/api/schema.gen"
import { SignInReactivationPrompt } from "@/components/auth/reactivate-account-prompt"
import { message, t } from "@/i18n"
import { useAuthAttempt } from "@/lib/auth-hooks"
import { clientLogger } from "@/lib/client-log"
import { passkeysSupported } from "@/lib/passkey-support"
import { currentUser, loadSession } from "@/lib/session"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { LinkIcon } from "@/ui/icons"

import { LoginForm } from "./login-page-inner"

/** An OIDC sign-in the server holds for this browser until it's linked. */
export interface PendingLink {
  provider: PublicOidcConfig
  /** The provider's username claim. */
  accountLabel: string | null
}

interface OAuthLinkPageProps {
  config: PublicAuthConfig
  link: PendingLink
  redirectTo?: string
  /**
   * Asks the server again whether the link is still pending: a failed
   * attempt may have used it up.
   */
  onStale: () => void
}

/**
 * Where an OAuth sign-in lands when its username claim names an existing
 * account. The server keeps that sign-in for this browser, so neither linking
 * it nor creating an account from it goes back to the provider. Signed out,
 * the page asks the user to sign in to the account; every sign-in method
 * returns here. Signed in, it links on a click and names the provider account,
 * so someone else on a shared browser can tell it isn't theirs.
 */
export function OAuthLinkPage(props: OAuthLinkPageProps) {
  return (
    <Show
      when={currentUser()}
      fallback={
        <OAuthLinkSignIn
          config={props.config}
          link={props.link}
          onStale={props.onStale}
        />
      }
    >
      {(user) => (
        <OAuthLinkConfirm
          link={props.link}
          username={user().username}
          redirectTo={props.redirectTo}
          onStale={props.onStale}
        />
      )}
    </Show>
  )
}

function OAuthLinkSignIn(props: Omit<OAuthLinkPageProps, "redirectTo">) {
  const location = useLocation()
  // This page, link param included, so signing in comes back to confirm.
  // The guard lets a signed-in visitor stay here, and the page switches to
  // the confirm step by itself.
  const returnTo = () => location.pathname + location.search
  const [reactivationRequired, setReactivationRequired] = createSignal(false)
  const { pending, run } = useAuthAttempt(
    "OAuth sign-up",
    message("OAuth sign-in failed"),
    {
      onReactivationRequired: () => setReactivationRequired(true),
      onFailure: async () => {
        // Another tab may have signed in, or the attempt used up the pending link.
        await loadSession()
        props.onStale()
      },
    },
  )
  const displayName = () => props.link.provider.displayName
  // Signing in with SSO again would only match the claim again and nest
  // another link redirect, so offer the other sign-in methods.
  const signInConfig = () => ({ ...props.config, oidc: null })

  async function createAccount() {
    const { url } = await api.signUpPendingOAuth()
    window.location.assign(url)
  }

  return (
    <>
      <LoginForm
        config={signInConfig()}
        passkeySupported={passkeysSupported()}
        redirectTo={returnTo()}
        onReactivationRequired={() => setReactivationRequired(true)}
        notice={
          // The form sits on the clip wall, so tint an opaque surface rather
          // than letting the wall show through the text.
          <Callout
            tone="info"
            class="mb-6 bg-[color-mix(in_srgb,var(--info)_12%,var(--surface))]"
          >
            <LinkIcon />
            <p>
              {t(
                "Your {provider} username matches an existing account. Sign in to that account to link {provider}.",
                { provider: displayName() },
              )}
            </p>
          </Callout>
        }
        footer={
          props.link.provider.allowSignUp ? (
            <p class="text-foreground-muted mt-6 text-center text-sm">
              {t("Not your account?")}{" "}
              <button
                type="button"
                class="text-foreground hover:text-accent font-medium underline-offset-4 hover:underline disabled:opacity-50"
                disabled={pending()}
                onClick={() => void run(createAccount)}
              >
                {t("Create a new account")}
              </button>
            </p>
          ) : null
        }
      />
      <SignInReactivationPrompt
        open={reactivationRequired()}
        redirectTo={returnTo()}
        onDismiss={() => setReactivationRequired(false)}
      />
    </>
  )
}

function OAuthLinkConfirm(props: {
  link: PendingLink
  username: string
  redirectTo?: string
  onStale: () => void
}) {
  const navigate = useNavigate()
  const displayName = () => props.link.provider.displayName
  const { pending, run } = useAuthAttempt(
    "OAuth link",
    message("Couldn't link account"),
    {
      onFailure: () => props.onStale(),
    },
  )

  async function link() {
    const { url } = await api.linkPendingOAuth()
    window.location.assign(url)
  }

  async function skip() {
    try {
      await api.discardPendingOAuthLink()
    } catch (cause) {
      // It expires on its own, so leaving it behind is harmless.
      clientLogger.warn("[auth] Discarding pending OAuth link failed.", cause)
    }
    if (props.redirectTo) window.location.assign(props.redirectTo)
    else navigate("/", { replace: true })
  }

  return (
    <>
      <div class="mb-8 space-y-1.5">
        <h2 class="text-foreground text-2xl font-semibold tracking-[-0.02em]">
          {t("Link {provider}", { provider: displayName() })}
        </h2>
        <p class="text-foreground-muted text-sm">
          {props.link.accountLabel
            ? t(
                "Signed in as {username}. Link the {provider} account {account} to sign in with it next time.",
                {
                  username: props.username,
                  provider: displayName(),
                  account: props.link.accountLabel,
                },
              )
            : t(
                "Signed in as {username}. Link your {provider} account to sign in with it next time.",
                { username: props.username, provider: displayName() },
              )}
        </p>
      </div>
      <div class="flex flex-col gap-3">
        <Button
          type="button"
          size="lg"
          class="w-full gap-3"
          disabled={pending()}
          onClick={() => void run(link)}
        >
          <LinkIcon class="size-4" />
          {pending()
            ? t("Linking…")
            : t("Link {provider}", { provider: displayName() })}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="lg"
          class="w-full"
          disabled={pending()}
          onClick={() => void run(skip)}
        >
          {t("Not now")}
        </Button>
      </div>
    </>
  )
}
