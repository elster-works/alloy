import { revalidate } from "@solidjs/router"
import { createMemo, createSignal, For, onSettled, Show } from "solid-js"

import { api } from "@/api/client"
import type { LinkedAccount, PublicAuthConfig } from "@/api/schema.gen"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import {
  isAuthAttemptCancellation,
  reportAuthFlowFailure,
} from "@/lib/auth-flow"
import {
  consumeCurrentQueryParam,
  currentUrlWithQueryParam,
} from "@/lib/browser-url"
import { errorMessage } from "@/lib/error-message"
import { loadSession } from "@/lib/session"
import { Callout } from "@/ui/components/callout"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { List, ListItem } from "@/ui/components/list"
import {
  CircleAlertIcon,
  Link2OffIcon,
  LinkIcon,
  UserKeyIcon,
} from "@/ui/icons"

const OAUTH_LINKED_QUERY_KEY = "oauthLinked"
/** Error target of a failed link, which has no account row yet. */
const LINK_TARGET = "link"

export function shouldShowLinkedAccountsCard(
  config: PublicAuthConfig,
  accounts: LinkedAccount[],
): boolean {
  return config.oidc !== null || accounts.length > 0
}

type LinkedAccountsCardProps = {
  accounts: LinkedAccount[]
  config: PublicAuthConfig
  hasPasskeySignIn: boolean
  /** Refetches the accounts in the background. */
  onRefresh: () => void
  /** Drops an unlinked account from the shown list at once. */
  onUnlinked: (account: LinkedAccount) => void
}

export function LinkedAccountsCard(props: LinkedAccountsCardProps) {
  const actions = useLinkedAccountActions(props)

  return (
    <SettingsSubsection id="linked-accounts" title={t("Linked accounts")}>
      <Show when={actions.actionError()}>
        {(failure) => (
          <Callout tone="destructive" class="mb-3">
            <CircleAlertIcon />
            <span>{failure().message}</span>
          </Callout>
        )}
      </Show>
      <AccountsList
        accounts={props.accounts}
        config={props.config}
        hasPasskeySignIn={props.hasPasskeySignIn}
        linking={actions.linking()}
        unlinkingId={actions.unlinkingId()}
        actionErrorTarget={actions.actionError()?.target ?? null}
        onLink={actions.onLink}
        onUnlink={actions.onUnlink}
      />
    </SettingsSubsection>
  )
}

function useLinkedAccountActions(props: LinkedAccountsCardProps) {
  const [refreshError, setRefreshError] = createSignal<string | null>(null)
  const [linking, setLinking] = createSignal(false)
  const [linkError, setLinkError] = createSignal<string | null>(null)
  const [unlinking, setUnlinking] = createSignal<LinkedAccount | null>(null)
  const [unlinkError, setUnlinkError] = createSignal<{
    target: string
    message: string
  } | null>(null)

  // Back from the provider after linking: catch the accounts, the session
  // (a managed username may have changed) and every cached read up.
  onSettled(() => {
    if (consumeCurrentQueryParam(OAUTH_LINKED_QUERY_KEY) !== "1") return
    let active = true
    void (async () => {
      try {
        props.onRefresh()
        await loadSession()
        revalidate()
      } catch (cause) {
        if (active) {
          setRefreshError(
            errorMessage(cause, t("Couldn't refresh linked accounts")),
          )
        }
      }
    })()
    return () => {
      active = false
    }
  })

  async function link() {
    setLinking(true)
    setLinkError(null)
    try {
      const { url } = await api.linkMyAccount({
        body: {
          callbackURL: currentUrlWithQueryParam(OAUTH_LINKED_QUERY_KEY, "1"),
        },
      })
      // Stays busy: the page is about to leave for the provider.
      window.location.assign(url)
    } catch (cause) {
      reportAuthFlowFailure("OAuth link", t("Couldn't start link flow"), cause)
      setLinkError(
        isAuthAttemptCancellation(cause)
          ? t("Auth attempt cancelled.")
          : errorMessage(cause, t("Couldn't start link flow")),
      )
      setLinking(false)
    }
  }

  async function unlink(account: LinkedAccount) {
    setUnlinking(account)
    setUnlinkError(null)
    try {
      if (!canRemoveAccount(account, props.accounts, props.hasPasskeySignIn)) {
        throw new Error(
          t(
            "This is your last enabled sign-in method. Link another before removing it.",
          ),
        )
      }
      await api.unlinkMyAccount({ path: { linkId: account.id } })
      // The unlink saved; drop the row now and let the refetch catch up
      // without turning a refresh failure into "Couldn't unlink".
      props.onUnlinked(account)
      props.onRefresh()
    } catch (cause) {
      setUnlinkError({
        target: account.id,
        message: errorMessage(cause, t("Couldn't unlink")),
      })
    } finally {
      setUnlinking(null)
    }
  }

  // One error slot: starting either action clears the other's failure.
  const actionError = createMemo(() => {
    const linkFailure = linkError()
    if (linkFailure) return { target: LINK_TARGET, message: linkFailure }
    const unlinkFailure = unlinkError()
    if (unlinkFailure) return unlinkFailure
    const refreshFailure = refreshError()
    if (refreshFailure) return { target: "refresh", message: refreshFailure }
    return null
  })

  return {
    linking,
    unlinkingId: () => unlinking()?.id ?? null,
    actionError,
    onLink: () => {
      if (linking()) return
      setUnlinkError(null)
      setRefreshError(null)
      void link()
    },
    onUnlink: (account: LinkedAccount) => {
      if (unlinking()) return
      setLinkError(null)
      setRefreshError(null)
      void unlink(account)
    },
  }
}

type AccountsListProps = {
  accounts: LinkedAccount[]
  config: PublicAuthConfig
  hasPasskeySignIn: boolean
  linking: boolean
  unlinkingId: string | null
  actionErrorTarget: string | null
  onLink: () => void
  onUnlink: (account: LinkedAccount) => void
}

function AccountsList(props: AccountsListProps) {
  return (
    <List>
      <For each={props.accounts} keyed={(account) => account.id}>
        {(account) => (
          <AccountRow
            label={
              (account().usable && props.config.oidc?.displayName) ||
              t("Single sign-on")
            }
            sublabel={
              account().usable
                ? linkedAccountLabel(account())
                : t("{label} · No longer configured", {
                    label: linkedAccountLabel(account()),
                  })
            }
            busy={props.unlinkingId === account().id}
            failed={props.actionErrorTarget === account().id}
            canUnlink={canRemoveAccount(
              account(),
              props.accounts,
              props.hasPasskeySignIn,
            )}
            onAction={() => props.onUnlink(account())}
          />
        )}
      </For>

      {/* A link made at an earlier provider does not count. */}
      <Show
        when={
          !props.accounts.some((account) => account.usable) && props.config.oidc
        }
      >
        {(oidc) => (
          <LinkRow
            label={oidc().displayName}
            busy={props.linking}
            failed={props.actionErrorTarget === LINK_TARGET}
            onLink={props.onLink}
          />
        )}
      </Show>
    </List>
  )
}

function linkedAccountLabel(account: LinkedAccount): string {
  return account.accountLabel
    ? t("Connected as {label}", { label: account.accountLabel })
    : t("Connected")
}

function LinkRow(props: {
  label: string
  busy: boolean
  failed: boolean
  onLink: () => void
}) {
  return (
    <ListItem>
      <div class="flex min-w-0 flex-1 items-center gap-3">
        <ProviderIcon />
        <div class="min-w-0">
          <div class="text-sm font-medium">{props.label}</div>
          <p class="text-foreground-dim text-xs">{t("Not linked")}</p>
        </div>
      </div>
      <FeedbackButton
        type="button"
        variant="secondary"
        size="sm"
        class="shrink-0"
        disabled={props.busy}
        state={props.busy ? "pending" : props.failed ? "error" : "idle"}
        pendingLabel={t("Redirecting…")}
        errorLabel={t("Try again")}
        onClick={() => props.onLink()}
      >
        <LinkIcon />
        {t("Link")}
      </FeedbackButton>
    </ListItem>
  )
}

type AccountRowProps = {
  label: string
  sublabel: string
  busy: boolean
  failed: boolean
  canUnlink: boolean
  onAction: () => void
}

function AccountRow(props: AccountRowProps) {
  return (
    <ListItem>
      <div class="flex min-w-0 flex-1 items-center gap-3">
        <ProviderIcon />
        <div class="min-w-0">
          <div class="text-sm font-medium">{props.label}</div>
          <p class="text-foreground-dim text-xs">{props.sublabel}</p>
        </div>
      </div>
      <FeedbackButton
        type="button"
        variant="secondary"
        size="sm"
        class="shrink-0"
        disabled={props.busy || !props.canUnlink}
        state={props.busy ? "pending" : props.failed ? "error" : "idle"}
        pendingLabel={t("Removing…")}
        errorLabel={t("Try again")}
        onClick={() => props.onAction()}
        title={
          props.canUnlink
            ? undefined
            : t("Link another enabled sign-in method before removing this one")
        }
      >
        <Link2OffIcon />
        {t("Unlink")}
      </FeedbackButton>
    </ListItem>
  )
}

function ProviderIcon() {
  return (
    <span class="border-border inline-flex size-8 shrink-0 items-center justify-center rounded-md border">
      <UserKeyIcon class="size-4" />
    </span>
  )
}

function canRemoveAccount(
  target: LinkedAccount,
  accounts: LinkedAccount[],
  hasPasskeySignIn: boolean,
): boolean {
  if (hasPasskeySignIn) return true
  // Another linked account keeps a way in only if it can sign in.
  return accounts.some((account) => account.usable && account.id !== target.id)
}
