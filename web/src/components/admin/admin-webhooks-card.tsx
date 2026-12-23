import { revalidate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import {
  action,
  createMemo,
  createOptimistic,
  createSignal,
  Errored,
  For,
  Loading,
  Show,
} from "solid-js"

import { api } from "@/api/client"
import { SettingsEmpty } from "@/components/routes/settings/settings-empty"
import { SettingsIntro } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { formatRelativeTime } from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { List, ListItemButton } from "@/ui/components/list"
import { LoadingState } from "@/ui/components/loading-state"
import { Switch } from "@/ui/components/switch"
import { WebhookIcon, SendIcon, Trash2Icon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

import { adminLoadError } from "./admin-load-error"
import {
  getAdminWebhooks,
  WEBHOOK_PROVIDER_LABELS,
  type AdminWebhookRow,
} from "./admin-webhook-data"
import { CreateWebhookDialog, EditWebhookDialog } from "./admin-webhook-dialogs"

export function AdminWebhooksCard() {
  const webhooks = createMemo(() => getAdminWebhooks())

  return (
    <Loading fallback={<LoadingState variant="panel" />}>
      <div class="flex flex-col gap-4">
        <Errored fallback={adminLoadError(t("Couldn't load webhooks"))}>
          <Show
            when={webhooks().length > 0}
            fallback={
              <SettingsEmpty
                icon={WebhookIcon}
                title={t("No webhooks yet")}
                description={t(
                  "Announces public clips once per webhook. Authors can opt out.",
                )}
              >
                <CreateWebhookDialog />
              </SettingsEmpty>
            }
          >
            <SettingsIntro action={<CreateWebhookDialog />}>
              <p>
                {t(
                  "Announces public clips once per webhook. Authors can opt out.",
                )}
              </p>
            </SettingsIntro>

            <List>
              <For each={webhooks()} keyed={(webhook) => webhook.id}>
                {(webhook) => <AdminWebhookListRow webhook={webhook()} />}
              </For>
            </List>
          </Show>
        </Errored>
      </div>
    </Loading>
  )
}

const deleteWebhook = action(async function* (webhookId: string) {
  await api.deleteAdminWebhook({ path: { webhookId } })
  yield
  revalidate(getAdminWebhooks.key)
})

/**
 * The row opens the editor for the webhook's name and endpoint. The switch,
 * the test and delete act on the stored webhook right away, so they stay on
 * the row instead of behind the editor.
 */
function AdminWebhookListRow(props: { webhook: AdminWebhookRow }) {
  const sendTestFeedback = useActionFeedback()
  const [openDialog, setOpenDialog] = createSignal<"edit" | "delete" | null>(
    null,
  )
  // The switch moves at once; the refetched list settles it.
  const [enabled, setEnabled] = createOptimistic(() => props.webhook.enabled)

  const toggle = action(async function* (next: boolean) {
    setEnabled(next)
    await api.updateAdminWebhook({
      path: { webhookId: props.webhook.id },
      body: { enabled: next },
    })
    yield
    revalidate(getAdminWebhooks.key)
  })
  const onToggle = (next: boolean) => {
    toggle(next).catch((cause: unknown) =>
      toast.error(errorMessage(cause, t("Couldn't update webhook"))),
    )
  }

  // A test is a successful call whatever the endpoint answered; its outcome
  // is in the body. Tests are not recorded, so nothing needs refetching.
  const sendTest = async () => {
    try {
      const result = await api.testAdminWebhook({
        path: { webhookId: props.webhook.id },
      })
      if (!result.ok) throw new Error(result.error ?? t("Couldn't send test"))
    } catch (cause) {
      toast.error(errorMessage(cause, t("Couldn't send test")))
      throw cause
    }
  }

  return (
    <>
      <ListItemButton
        onClick={() => setOpenDialog("edit")}
        actions={
          <>
            <Switch
              class="mr-1.5"
              checked={enabled()}
              onCheckedChange={onToggle}
              aria-label={t("Enable {name}", { name: props.webhook.name })}
            />
            <FeedbackButton
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("Send test")}
              state={sendTestFeedback.feedback().state}
              pendingLabel={<span class="sr-only">{t("Sending...")}</span>}
              successLabel={<span class="sr-only">{t("Test delivered")}</span>}
              errorLabel={<span class="sr-only">{t("Try again")}</span>}
              onClick={() =>
                void sendTestFeedback.run(sendTest, t("Couldn't send test"))
              }
            >
              <SendIcon />
            </FeedbackButton>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("Delete webhook")}
              onClick={() => setOpenDialog("delete")}
            >
              <Trash2Icon />
            </Button>
          </>
        }
      >
        <span
          class={cn(
            "flex min-w-0 flex-1 flex-col gap-0.5",
            !enabled() && "opacity-60",
          )}
        >
          <span class="text-md truncate font-semibold sm:text-base">
            {props.webhook.name}
          </span>
          <span class="text-foreground-dim truncate text-sm sm:text-xs">
            {WEBHOOK_PROVIDER_LABELS[props.webhook.provider]}
            {" · "}
            <WebhookDeliveryStatus
              webhook={props.webhook}
              enabled={enabled()}
            />
          </span>
        </span>
      </ListItemButton>
      <EditWebhookDialog
        webhook={props.webhook}
        open={openDialog() === "edit"}
        onOpenChange={(open) => setOpenDialog(open ? "edit" : null)}
      />
      <ConfirmDeleteDialog
        open={openDialog() === "delete"}
        onOpenChange={(open) => setOpenDialog(open ? "delete" : null)}
        title={t("Delete this webhook?")}
        description={t(
          "It stops receiving announcements. Clips it already received are not re-sent if you add it back.",
        )}
        confirmLabel={t("Delete")}
        pendingLabel={t("Deleting")}
        fallbackError={t("Couldn't delete webhook")}
        onConfirm={() => deleteWebhook(props.webhook.id)}
      />
    </>
  )
}

function WebhookDeliveryStatus(props: {
  webhook: AdminWebhookRow
  enabled: boolean
}): JSX.Element {
  const time = () =>
    props.webhook.lastDeliveryAt
      ? formatRelativeTime(props.webhook.lastDeliveryAt)
      : ""

  return (
    <Show when={props.enabled} fallback={t("Paused")}>
      <Show when={props.webhook.lastDeliveryAt} fallback={t("Never used")}>
        <Show
          when={props.webhook.consecutiveFailures > 0}
          fallback={t("Delivered {time}", { time: time() })}
        >
          <span
            class="text-destructive"
            title={props.webhook.lastDeliveryError ?? undefined}
          >
            {t("Failed {time}", { time: time() })}
          </span>
        </Show>
      </Show>
    </Show>
  )
}
