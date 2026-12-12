import { query, revalidate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createSignal, Errored, Loading, Show } from "solid-js"

import { api } from "@/api/client"
import type { NewRecoveryKey } from "@/api/schema.gen"
import { RecoveryKeyDisplay } from "@/components/auth/recovery-key-display"
import { LoadErrorCallout } from "@/components/routes/load-error"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { formatCalendarDate } from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { currentUser } from "@/lib/session"
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/ui/components/alert-dialog"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { FieldError } from "@/ui/components/field"
import { List, ListItem } from "@/ui/components/list"
import { KeySquareIcon, RefreshCwIcon } from "@/ui/icons"

const getMyRecoveryKey = query(() => api.getMyRecoveryKey(), "myRecoveryKey")

function RecoveryKeySubsection(props: {
  action?: JSX.Element
  children: JSX.Element
}) {
  return (
    <SettingsSubsection
      id="recovery-key"
      title={t("Recovery key")}
      hint={t("Shown once. Recovers your account if you lose all passkeys.")}
      action={props.action}
    >
      {props.children}
    </SettingsSubsection>
  )
}

/**
 * Whether the account has a recovery key, and a way to make one. Loads on
 * its own, so a failure here leaves the other security settings in place.
 */
export function RecoveryKeyCard() {
  return (
    <Errored fallback={recoveryKeyLoadError}>
      <Loading fallback={null}>
        <RecoveryKeyStatus />
      </Loading>
    </Errored>
  )
}

function RecoveryKeyStatus() {
  // The server's answer, replaced by a new key's date as soon as it is made.
  const [createdAt, setCreatedAt] = createSignal(
    async () => (await getMyRecoveryKey()).createdAt,
  )
  const [confirmOpen, setConfirmOpen] = createSignal(false)
  const [shown, setShown] = createSignal<NewRecoveryKey | null>(null)
  // Lives outside the dialogs, so closing one mid-request still shows the
  // key that request made.
  const [pending, setPending] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)

  async function create() {
    if (pending()) return
    setPending(true)
    setError(null)
    try {
      const key = await api.rotateMyRecoveryKey()
      setConfirmOpen(false)
      setShown(key)
      setCreatedAt(key.createdAt)
    } catch (cause) {
      setError(errorMessage(cause, t("Could not create a recovery key")))
    } finally {
      setPending(false)
    }
  }

  function dismissKey() {
    setShown(null)
    setError(null)
  }

  return (
    <RecoveryKeySubsection
      action={
        <Show
          when={createdAt() !== null}
          fallback={
            <FeedbackButton
              type="button"
              variant="secondary"
              state={pending() ? "pending" : error() ? "error" : "idle"}
              pendingLabel={t("Creating…")}
              errorLabel={t("Try again")}
              disabled={pending()}
              onClick={() => void create()}
            >
              <KeySquareIcon />
              {t("Create recovery key")}
            </FeedbackButton>
          }
        >
          <Button
            type="button"
            variant="secondary"
            disabled={pending()}
            onClick={() => {
              setError(null)
              setConfirmOpen(true)
            }}
          >
            <RefreshCwIcon />
            {t("Replace recovery key")}
          </Button>
        </Show>
      }
    >
      <Show
        when={createdAt()}
        fallback={
          <p class="text-foreground-dim text-xs">{t("No recovery key yet.")}</p>
        }
      >
        {(date) => (
          <List>
            <ListItem>
              <div class="min-w-0 flex-1">
                <div class="truncate text-sm font-medium">
                  {t("Recovery key")}
                </div>
                <p class="text-foreground-dim truncate text-xs">
                  {t("Created {date}", { date: formatCalendarDate(date()) })}
                </p>
              </div>
            </ListItem>
          </List>
        )}
      </Show>
      <FieldError>{confirmOpen() ? null : error()}</FieldError>

      <ConfirmActionDialog
        open={confirmOpen()}
        onOpenChange={(open) => {
          if (!open && !pending()) setConfirmOpen(false)
        }}
        title={t("Replace your recovery key?")}
        description={t(
          "Your current recovery key stops working as soon as the new one is made.",
        )}
        confirmLabel={t("Replace recovery key")}
        pendingLabel={t("Creating…")}
        pending={pending()}
        error={confirmOpen() ? (error() ?? undefined) : undefined}
        confirmVariant="destructive"
        onConfirm={() => void create()}
      />

      <AlertDialog
        open={shown() !== null}
        onOpenChange={(open) => {
          if (!open) dismissKey()
        }}
      >
        <Show when={shown()}>
          {(key) => (
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t("Your new recovery key")}
                </AlertDialogTitle>
                <AlertDialogDescription>
                  {t(
                    "Keep it somewhere safe, like a password manager or a printout.",
                  )}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <RecoveryKeyDisplay
                recoveryKey={key()}
                username={currentUser()?.username ?? ""}
              />
              <AlertDialogFooter>
                <Button
                  type="button"
                  variant="primary"
                  onClick={() => dismissKey()}
                >
                  {t("I've saved it")}
                </Button>
              </AlertDialogFooter>
            </AlertDialogContent>
          )}
        </Show>
      </AlertDialog>
    </RecoveryKeySubsection>
  )
}

/** The load failure, with a retry that refetches before re-rendering. */
function recoveryKeyLoadError(error: () => unknown, reset: () => void) {
  return (
    <RecoveryKeySubsection>
      <LoadErrorCallout
        message={errorMessage(error(), t("Could not load the recovery key"))}
        onRetry={() => {
          revalidate(getMyRecoveryKey.key)
          reset()
        }}
      />
    </RecoveryKeySubsection>
  )
}
