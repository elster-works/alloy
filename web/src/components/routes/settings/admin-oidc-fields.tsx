import type { ComponentProps, JSX } from "@solidjs/web"
import { omit } from "solid-js"

import { LimitedInput } from "@/components/form/limited-field"
import { t } from "@/i18n"
import { copyTextToClipboard } from "@/lib/clipboard"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SettingRow } from "@/ui/components/setting-row"
import { CopyIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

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
  ComponentProps<typeof LimitedInput>,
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
      <LimitedInput
        id={props.id}
        value={props.value}
        onInput={(event) => props.onChange(event.currentTarget.value)}
        class={cn("w-full", props.wide ? "@lg:w-96" : "@lg:w-56")}
        {...rest}
      />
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
        title={copyFeedback.feedback().message}
        onClick={() => void copyCallbackUrl()}
      >
        <CopyIcon />
      </FeedbackButton>
    </SettingRow>
  )
}
