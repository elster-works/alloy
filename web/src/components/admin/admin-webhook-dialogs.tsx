import { revalidate } from "@solidjs/router"
import { action, createSignal, For, Show } from "solid-js"

import { api } from "@/api/client"
import type { WebhookProvider } from "@/api/schema.gen"
import { LimitedInput } from "@/components/form/limited-field"
import { t } from "@/i18n"
import { WEBHOOK_PROVIDERS } from "@/lib/contracts"
import { errorMessage } from "@/lib/error-message"
import { createForm } from "@/lib/form"
import { Button } from "@/ui/components/button"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@/ui/components/field"
import { Input } from "@/ui/components/input"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
  ResponsiveDialogTrigger,
} from "@/ui/components/responsive-dialog"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { useDialogSession } from "@/ui/hooks/use-dialog-session"
import { PlusIcon } from "@/ui/icons"

import { AdminDialogFooter } from "./admin-dialog-footer"
import {
  getAdminWebhooks,
  WEBHOOK_PROVIDER_LABELS,
  WEBHOOK_URL_PLACEHOLDERS,
  type AdminWebhookRow,
} from "./admin-webhook-data"

export function CreateWebhookDialog() {
  const [open, setOpen] = createSignal(false)
  const session = useDialogSession(open, () => setOpen(false))

  return (
    <ResponsiveDialog open={open()} onOpenChange={setOpen}>
      <ResponsiveDialogTrigger
        render={(triggerProps) => (
          <Button {...triggerProps} type="button" variant="secondary">
            <PlusIcon />
            {t("Add webhook")}
          </Button>
        )}
      />
      <ResponsiveDialogContent>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t("New webhook")}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t(
              "Public clips are announced here as soon as they finish encoding.",
            )}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <Show when={session()} keyed>
          {(opening) => <WebhookForm initialName="" onSaved={opening.close} />}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

export function EditWebhookDialog(props: {
  webhook: AdminWebhookRow
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const session = useDialogSession(
    () => props.open,
    () => props.onOpenChange(false),
  )
  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <ResponsiveDialogContent>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t("Edit webhook")}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {WEBHOOK_PROVIDER_LABELS[props.webhook.provider]} ·{" "}
            {props.webhook.url}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <Show when={session()} keyed>
          {(opening) => (
            <WebhookForm
              initialName={props.webhook.name}
              webhook={props.webhook}
              onSaved={opening.close}
            />
          )}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

type WebhookValues = {
  name: string
  provider: WebhookProvider
  url: string
  secret: string
}

function WebhookForm(props: {
  initialName: string
  webhook?: AdminWebhookRow
  onSaved: () => void
}) {
  const save = action(async function* (values: WebhookValues) {
    const webhook = props.webhook
    const name = values.name.trim()
    const url = values.url.trim()
    const provider = webhook?.provider ?? values.provider
    const secret = (provider === "generic" && values.secret) || undefined
    if (webhook) {
      // A masked URL and a secret never round-trip. Omit blank fields to keep them.
      await api.updateAdminWebhook({
        path: { webhookId: webhook.id },
        body: { name, url: url || undefined, secret },
      })
    } else {
      await api.createAdminWebhook({ body: { name, provider, url, secret } })
    }
    yield
    revalidate(getAdminWebhooks.key)
  })
  const form = createForm<WebhookValues>({
    defaultValues: {
      name: props.initialName,
      provider: "discord",
      url: "",
      secret: "",
    },
    onSubmit: async (values) => {
      await save(values)
      props.onSaved()
    },
  })
  const provider = () => props.webhook?.provider ?? form.values.provider
  const prefix = () => (props.webhook ? "edit-webhook" : "new-webhook")
  const error = () => {
    const cause = form.submitError()
    return cause
      ? errorMessage(
          cause,
          props.webhook
            ? t("Couldn't save webhook")
            : t("Couldn't create webhook"),
        )
      : null
  }

  return (
    <form onSubmit={form.handleSubmit}>
      <ResponsiveDialogBody class="flex flex-col gap-4">
        <Field>
          <FieldLabel for={`${prefix()}-name`}>{t("Name")}</FieldLabel>
          <LimitedInput
            id={`${prefix()}-name`}
            value={form.values.name}
            onInput={(event) =>
              form.setValue("name", event.currentTarget.value)
            }
            placeholder={props.webhook ? undefined : t("e.g. #clips")}
            maxCharacters={80}
            required
          />
        </Field>
        <Show when={!props.webhook}>
          <Field>
            <FieldLabel for="new-webhook-provider">{t("Provider")}</FieldLabel>
            <Select
              value={provider()}
              onValueChange={(value) => {
                const next = WEBHOOK_PROVIDERS.find((item) => item === value)
                if (next) form.setValue("provider", next)
              }}
            >
              <SelectTrigger id="new-webhook-provider" size="sm">
                <SelectValue>{WEBHOOK_PROVIDER_LABELS[provider()]}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <For each={WEBHOOK_PROVIDERS}>
                  {(option) => (
                    <SelectItem value={option}>
                      {WEBHOOK_PROVIDER_LABELS[option]}
                    </SelectItem>
                  )}
                </For>
              </SelectContent>
            </Select>
            <FieldDescription>
              {provider() === "generic"
                ? t("Your endpoint receives a signed JSON payload.")
                : t("{provider} renders the clip link as a playable preview.", {
                    provider: WEBHOOK_PROVIDER_LABELS[provider()],
                  })}
            </FieldDescription>
          </Field>
        </Show>
        <Field>
          <FieldLabel for={`${prefix()}-url`}>{t("Endpoint URL")}</FieldLabel>
          <Input
            id={`${prefix()}-url`}
            value={form.values.url}
            onInput={(event) => form.setValue("url", event.currentTarget.value)}
            placeholder={
              props.webhook?.url ?? WEBHOOK_URL_PLACEHOLDERS[provider()]
            }
            type="url"
            required={!props.webhook}
          />
          <Show when={props.webhook}>
            <FieldDescription>
              {t("Leave blank to keep the current URL.")}
            </FieldDescription>
          </Show>
        </Field>
        <Show when={provider() === "generic"}>
          <Field>
            <FieldLabel for={`${prefix()}-secret`}>
              {t("Signing secret")}
            </FieldLabel>
            <LimitedInput
              id={`${prefix()}-secret`}
              value={form.values.secret}
              onInput={(event) =>
                form.setValue("secret", event.currentTarget.value)
              }
              type="password"
              autocomplete="off"
              maxCharacters={200}
            />
            <FieldDescription>
              {props.webhook?.secretSet
                ? t("Leave blank to keep the current secret.")
                : t(
                    "Used to sign each payload so your endpoint can verify it.",
                  )}
            </FieldDescription>
          </Field>
        </Show>
        <FieldError>{error()}</FieldError>
      </ResponsiveDialogBody>
      <AdminDialogFooter
        pending={form.isSubmitting()}
        failed={Boolean(error())}
        pendingLabel={t("Saving…")}
      >
        {t("Save")}
      </AdminDialogFooter>
    </form>
  )
}
