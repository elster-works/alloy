import type { ComponentProps, JSX } from "@solidjs/web"
import { For, omit } from "solid-js"

import type { OidcTokenAuthMethod } from "@/api/schema.gen"
import { t } from "@/i18n"
import { copyTextToClipboard } from "@/lib/clipboard"
import {
  useActionFeedback,
  type ActionFeedback,
} from "@/lib/use-action-feedback"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { Input } from "@/ui/components/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { SettingRow } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import { CopyIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

const TOKEN_AUTH_METHODS = [
  "client_secret_post",
  "client_secret_basic",
] as const satisfies readonly OidcTokenAuthMethod[]

type TextRowProps = {
  id: string
  title: string
  hint?: JSX.Element
  description?: JSX.Element
  footer?: JSX.Element
  value: string
  onChange: (value: string) => void
  /** URLs get the wide input; names and claims fit the narrow one. */
  wide?: boolean
} & Omit<
  ComponentProps<typeof Input>,
  "id" | "value" | "onChange" | "onInput" | "class" | "title"
>

/** A setting edited in a text input, with the input on the right. */
export function TextRow(props: TextRowProps) {
  const rest = omit(
    props,
    "id",
    "title",
    "hint",
    "description",
    "footer",
    "value",
    "onChange",
    "wide",
  )
  return (
    <SettingRow
      title={props.title}
      hint={props.hint}
      description={props.description}
      footer={props.footer}
      htmlFor={props.id}
      stack
    >
      <Input
        id={props.id}
        value={props.value}
        onInput={(event) => props.onChange(event.currentTarget.value)}
        class={cn("w-full", props.wide ? "@lg:w-96" : "@lg:w-56")}
        {...rest}
      />
    </SettingRow>
  )
}

export function ToggleRow(props: {
  title: string
  hint?: JSX.Element
  description?: JSX.Element
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <SettingRow
      title={props.title}
      hint={props.hint}
      description={props.description}
      align={props.description ? "start" : "center"}
    >
      <Switch
        checked={props.checked}
        onCheckedChange={(checked) => props.onCheckedChange(checked)}
      />
    </SettingRow>
  )
}

export function TokenAuthMethodRow(props: {
  id: string
  value: OidcTokenAuthMethod
  onChange: (value: OidcTokenAuthMethod) => void
}) {
  return (
    <SettingRow title={t("Token auth method")} htmlFor={props.id} stack>
      <Select
        value={props.value}
        onValueChange={(next) => {
          const method = TOKEN_AUTH_METHODS.find((option) => option === next)
          if (method) props.onChange(method)
        }}
      >
        <SelectTrigger id={props.id} size="sm" class="w-full @lg:w-56">
          <SelectValue>{tokenAuthMethodLabel(props.value)}</SelectValue>
        </SelectTrigger>
        <SelectContent align="end">
          <For each={TOKEN_AUTH_METHODS}>
            {(method) => (
              <SelectItem value={method}>
                {tokenAuthMethodLabel(method)}
              </SelectItem>
            )}
          </For>
        </SelectContent>
      </Select>
    </SettingRow>
  )
}

export function CallbackUrlRow(props: { id: string; value: string }) {
  const copyFeedback = useActionFeedback()
  async function copyCallbackUrl() {
    await copyFeedback.run(async () => {
      if (
        !(await copyTextToClipboard(props.value, {
          action: "copy OAuth callback URL",
        }))
      ) {
        throw new Error(t("Couldn't copy callback URL"))
      }
    }, t("Couldn't copy callback URL"))
  }

  return (
    <SettingRow
      title={t("Callback URL")}
      hint={t("Register this redirect URI with the provider.")}
      description={
        <code
          id={props.id}
          class="text-foreground block font-mono break-all select-all"
        >
          {props.value}
        </code>
      }
      align="start"
    >
      <FeedbackButton
        type="button"
        variant="outline"
        size="icon"
        aria-label={t("Copy callback URL")}
        state={copyFeedback.feedback().state}
        pendingLabel={<span class="sr-only">{t("Copying…")}</span>}
        successLabel={<span class="sr-only">{t("Copied")}</span>}
        errorLabel={<span class="sr-only">{t("Try again")}</span>}
        title={feedbackError(copyFeedback.feedback())}
        onClick={() => void copyCallbackUrl()}
      >
        <CopyIcon />
      </FeedbackButton>
    </SettingRow>
  )
}

function feedbackError(feedback: ActionFeedback): string | undefined {
  return feedback.state === "error" ? feedback.message : undefined
}

function tokenAuthMethodLabel(method: OidcTokenAuthMethod) {
  if (method === "client_secret_basic") {
    return t("Client secret basic")
  }
  return t("Client secret post")
}
