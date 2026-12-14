import { revalidate, useNavigate } from "@solidjs/router"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { signOutAfterAccountExit } from "@/lib/auth-flow"
import { currentUser, loadSession } from "@/lib/session"
import { useDialogAction } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { EyeOffIcon, RotateCcwIcon } from "@/ui/icons"

import { DeleteSettingRow } from "./delete-setting-row"

export function DangerZoneCard() {
  const navigate = useNavigate()
  const signOut = () => signOutAfterAccountExit(() => navigate("/login"))
  const [disabled, setDisabled] = createSignal(() =>
    Boolean(currentUser()?.disabledAt),
  )
  const [confirming, setConfirming] = createSignal(false)
  const { pending, error, submit, clearError } = useDialogAction()

  function disable() {
    submit(async () => {
      await api.disableMe()
      await signOut()
    }, t("Couldn't disable account"))
  }

  function reactivate() {
    submit(async () => {
      await api.reactivateMe()
      setDisabled(false)
      await loadSession()
      revalidate()
    }, t("Couldn't reactivate account"))
  }

  return (
    <SettingRows>
      <SettingRow
        stack
        title={disabled() ? t("Reactivate account") : t("Disable account")}
        description={
          disabled()
            ? t("Make your profile and clips visible again.")
            : t(
                "Hide your profile and clips until you reactivate your account.",
              )
        }
      >
        <Show
          when={disabled()}
          fallback={
            <ConfirmActionDialog
              renderTrigger={(triggerProps) => (
                <Button
                  {...triggerProps}
                  type="button"
                  variant="secondary"
                  size="sm"
                >
                  <EyeOffIcon />
                  {t("Disable")}
                </Button>
              )}
              open={confirming()}
              onOpenChange={(open) => {
                setConfirming(open)
                if (!open) clearError()
              }}
              title={t("Disable your account?")}
              description={t(
                "Your profile and clips will be hidden until you sign back in and reactivate.",
              )}
              confirmLabel={t("Disable account")}
              pendingLabel={t("Disabling...")}
              pending={pending()}
              onConfirm={disable}
            >
              <Show when={error()}>
                <p role="alert" class="text-destructive text-sm">
                  {error()}
                </p>
              </Show>
            </ConfirmActionDialog>
          }
        >
          <div class="flex flex-col items-end gap-1.5">
            <FeedbackButton
              type="button"
              variant="secondary"
              size="sm"
              onClick={reactivate}
              disabled={pending()}
              state={pending() ? "pending" : error() ? "error" : "idle"}
              pendingLabel={t("Reactivating...")}
              errorLabel={t("Try again")}
            >
              <RotateCcwIcon />
              {t("Reactivate")}
            </FeedbackButton>
            <Show when={error()}>
              <span role="alert" class="text-destructive text-xs">
                {error()}
              </span>
            </Show>
          </div>
        </Show>
      </SettingRow>
      <DeleteSettingRow
        label={t("Delete account")}
        description={t(
          "Permanently removes your account and clips. Can't be undone.",
        )}
        confirmTitle={t("Delete your account?")}
        confirmDescription={t("This can't be undone.")}
        disabled={pending()}
        fallbackError={t("Couldn't delete account")}
        onConfirm={async () => {
          await api.deleteMe()
          await signOut()
        }}
      />
    </SettingRows>
  )
}
