import { query, revalidate } from "@solidjs/router"
import { createMemo, createSignal, Errored, For, Loading, Show } from "solid-js"

import { api } from "@/api/client"
import type { AuthSessionSummary } from "@/api/schema.gen"
import { LoadErrorCallout } from "@/components/routes/load-error"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import {
  dateTime,
  formatCalendarDate,
  formatRelativeTime,
} from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { Badge } from "@/ui/components/badge"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import { List, ListItem } from "@/ui/components/list"
import { GlobeIcon, LogOutIcon, MonitorIcon, SmartphoneIcon } from "@/ui/icons"

// The server moves a session's last-seen time at most hourly, so anything
// more recent than that only says "within the last hour".
const LAST_SEEN_PRECISION_MS = 60 * 60 * 1000

/** The signed-in user's live sessions, current first. */
const getMySessions = query(async () => {
  const page = await api.listMySessions()
  return page.items
}, "mySessions")

export function SessionsCard() {
  return (
    <Errored fallback={sessionsLoadError}>
      {/* Nothing while the first load runs, like the other settings cards. */}
      <Loading fallback={null}>
        <SessionsList />
      </Loading>
    </Errored>
  )
}

function SessionsList() {
  const sessions = createMemo(() => getMySessions())
  const [sessionToRevoke, setSessionToRevoke] = createSignal<string | null>(
    null,
  )
  const [revokeOthersOpen, setRevokeOthersOpen] = createSignal(false)
  const [revokingOne, setRevokingOne] = createSignal(false)
  const [revokeOneError, setRevokeOneError] = createSignal<string | null>(null)
  const [revokingOthers, setRevokingOthers] = createSignal(false)
  const [revokeOthersError, setRevokeOthersError] = createSignal<string | null>(
    null,
  )

  const hasOtherSessions = createMemo(() =>
    sessions().some((session) => !session.current),
  )

  async function revokeSession(sessionId: string) {
    if (revokingOne()) return
    setRevokingOne(true)
    setRevokeOneError(null)
    try {
      await api.revokeMySession({ path: { sessionId } })
      setSessionToRevoke(null)
    } catch (cause) {
      setRevokeOneError(errorMessage(cause, t("Couldn't sign out session")))
    } finally {
      setRevokingOne(false)
      revalidate(getMySessions.key)
    }
  }

  async function revokeOthers() {
    if (revokingOthers()) return
    setRevokingOthers(true)
    setRevokeOthersError(null)
    try {
      await api.revokeMyOtherSessions()
      setRevokeOthersOpen(false)
    } catch (cause) {
      setRevokeOthersError(
        errorMessage(cause, t("Couldn't sign out other sessions")),
      )
    } finally {
      setRevokingOthers(false)
      revalidate(getMySessions.key)
    }
  }

  return (
    <SettingsSubsection
      id="sessions"
      title={t("Sessions")}
      action={
        <Show when={hasOtherSessions()}>
          <Button
            type="button"
            variant="secondary"
            onClick={() => {
              setRevokeOthersError(null)
              setRevokeOthersOpen(true)
            }}
          >
            <LogOutIcon />
            {t("Sign out other sessions")}
          </Button>
        </Show>
      }
    >
      <Show when={sessions().length > 0}>
        <List>
          <For each={sessions()} keyed={(session) => session.id}>
            {(session) => (
              <SessionRow
                session={session()}
                now={Date.now()}
                onSignOut={() => {
                  setRevokeOneError(null)
                  setSessionToRevoke(session().id)
                }}
              />
            )}
          </For>
        </List>
      </Show>
      <Show when={!hasOtherSessions()}>
        <p class="text-foreground-dim text-xs">
          {t("You're not signed in anywhere else.")}
        </p>
      </Show>
      <ConfirmActionDialog
        open={sessionToRevoke() !== null}
        onOpenChange={(open) => {
          if (!open && !revokingOne()) setSessionToRevoke(null)
        }}
        title={t("Sign out this session?")}
        description={t("That device will need to sign in again.")}
        confirmLabel={t("Sign out")}
        pendingLabel={t("Signing out…")}
        pending={revokingOne()}
        error={revokeOneError() ?? undefined}
        confirmVariant="destructive"
        onConfirm={() => {
          const sessionId = sessionToRevoke()
          if (sessionId !== null) void revokeSession(sessionId)
        }}
      />
      <ConfirmActionDialog
        open={revokeOthersOpen()}
        onOpenChange={(open) => {
          if (!open && !revokingOthers()) setRevokeOthersOpen(false)
        }}
        title={t("Sign out of all other sessions?")}
        description={t("Every other device will need to sign in again.")}
        confirmLabel={t("Sign out others")}
        pendingLabel={t("Signing out…")}
        pending={revokingOthers()}
        error={revokeOthersError() ?? undefined}
        confirmVariant="destructive"
        onConfirm={() => void revokeOthers()}
      />
    </SettingsSubsection>
  )
}

function SessionRow(props: {
  session: AuthSessionSummary
  now: number
  onSignOut: () => void
}) {
  const mobile = () =>
    props.session.os === "Android" || props.session.os === "iOS"
  const details = () =>
    [sessionActivity(props.session, props.now), props.session.ipAddress]
      .filter((detail) => detail !== null)
      .join(" · ")

  return (
    <ListItem>
      <span class="border-border inline-flex size-8 shrink-0 items-center justify-center rounded-md border">
        <Show
          when={props.session.clientKind === "desktop"}
          fallback={
            <Show when={mobile()} fallback={<GlobeIcon class="size-4" />}>
              <SmartphoneIcon class="size-4" />
            </Show>
          }
        >
          <MonitorIcon class="size-4" />
        </Show>
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex min-w-0 items-center gap-2">
          <span class="truncate text-sm font-medium">
            {sessionTitle(props.session)}
          </span>
          <Show when={props.session.current}>
            <Badge variant="accent" class="shrink-0">
              {t("This device")}
            </Badge>
          </Show>
        </div>
        <p
          class="text-foreground-dim truncate text-xs"
          title={t("Signed in {date}", {
            date: formatCalendarDate(props.session.createdAt),
          })}
        >
          {details()}
        </p>
      </div>
      <Show when={!props.session.current}>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          class="shrink-0"
          aria-label={t("Sign out this session")}
          title={t("Sign out this session")}
          onClick={() => props.onSignOut()}
        >
          <LogOutIcon class="size-3.5" />
        </Button>
      </Show>
    </ListItem>
  )
}

function sessionTitle(session: AuthSessionSummary): string {
  if (session.clientKind === "desktop") {
    return session.deviceName
      ? t("Alloy Desktop on {device}", { device: session.deviceName })
      : t("Alloy Desktop")
  }
  if (session.browser && session.os) {
    return t("{browser} on {os}", { browser: session.browser, os: session.os })
  }
  return session.browser ?? session.os ?? t("Unknown browser")
}

function sessionActivity(session: AuthSessionSummary, now: number): string {
  if (session.current) return t("Active now")
  const lastSeen = dateTime(session.lastSeenAt)
  if (lastSeen !== null && now - lastSeen < LAST_SEEN_PRECISION_MS) {
    return t("Active within the last hour")
  }
  return t("Last active {time}", {
    time: formatRelativeTime(session.lastSeenAt, now),
  })
}

/** The load failure, with a retry that refetches before re-rendering. */
function sessionsLoadError(error: () => unknown, reset: () => void) {
  return (
    <SettingsSubsection id="sessions" title={t("Sessions")}>
      <LoadErrorCallout
        message={errorMessage(error(), t("Couldn't load sessions"))}
        onRetry={() => {
          revalidate(getMySessions.key)
          reset()
        }}
      />
    </SettingsSubsection>
  )
}
