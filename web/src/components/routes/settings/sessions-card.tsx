import { query, revalidate } from "@solidjs/router"
import { createMemo, createSignal, Errored, For, Loading, Show } from "solid-js"

import { api } from "@/api/client"
import type { AuthSessionSummary } from "@/api/schema.gen"
import { PermissionBadges } from "@/components/permission-checklist"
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
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { List, ListItem } from "@/ui/components/list"
import { GlobeIcon, LogOutIcon, MonitorIcon, SmartphoneIcon } from "@/ui/icons"

import { SettingsEmpty } from "./settings-empty"

// The server moves a session's last-seen time at most hourly, so anything
// more recent than that only says "within the last hour".
const LAST_SEEN_PRECISION_MS = 60 * 60 * 1000

/** The signed-in user's live sessions, current first. */
const getMySessions = query(
  async () => (await api.listMySessions()).items,
  "mySessions",
)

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
  const hasOtherSessions = createMemo(() =>
    sessions().some((session) => !session.current),
  )
  const [open, setOpen] = createSignal(false)
  const [target, setTarget] = createSignal<AuthSessionSummary | "others">(
    "others",
  )
  const others = () => target() === "others"

  function requestSignOut(session: AuthSessionSummary | "others") {
    setTarget(session)
    setOpen(true)
  }

  async function signOut() {
    const session = target()
    if (session === "others") await api.revokeMyOtherSessions()
    else await api.revokeMySession({ path: { sessionId: session.id } })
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
            onClick={() => requestSignOut("others")}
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
                onSignOut={() => requestSignOut(session())}
              />
            )}
          </For>
        </List>
      </Show>
      <Show when={sessions().length === 0}>
        <SettingsEmpty
          compact
          icon={MonitorIcon}
          title={t("You're not signed in anywhere else.")}
        />
      </Show>
      <ConfirmDeleteDialog
        open={open()}
        onOpenChange={setOpen}
        title={
          others()
            ? t("Sign out of all other sessions?")
            : t("Sign out this session?")
        }
        description={
          others()
            ? t("Every other device will need to sign in again.")
            : t("That device will need to sign in again.")
        }
        confirmLabel={others() ? t("Sign out others") : t("Sign out")}
        pendingLabel={t("Signing out…")}
        fallbackError={
          others()
            ? t("Couldn't sign out other sessions")
            : t("Couldn't sign out session")
        }
        onConfirm={signOut}
        onSettled={() => revalidate(getMySessions.key)}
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
          when={props.session.clientKind === "device"}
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
        <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <span class="truncate text-sm font-medium">
            {sessionTitle(props.session)}
          </span>
          <Show when={props.session.current}>
            <Badge variant="accent" class="shrink-0">
              {t("This device")}
            </Badge>
          </Show>
          <Show when={props.session.permissions.length > 0}>
            <PermissionBadges
              class="contents [&>span]:h-auto [&>span]:min-h-5 [&>span]:whitespace-normal"
              permissions={props.session.permissions}
            />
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
  if (session.clientKind === "device") {
    return session.deviceName ?? t("Authorized device")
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
