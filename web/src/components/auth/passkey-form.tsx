import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import type { Form } from "@/lib/form"
import { Button } from "@/ui/components/button"
import { Field, FieldError, FieldLabel } from "@/ui/components/field"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/ui/components/input-group"
import { KeyRoundIcon, KeySquareIcon, UserIcon } from "@/ui/icons"

export function PasskeyField<Name extends "username" | "recoveryKey">(props: {
  form: Pick<
    Form<Record<Name, string>>,
    "values" | "setValue" | "blur" | "shownErrors" | "isSubmitting"
  >
  name: Name
  placeholder?: string
}) {
  const recovery = () => props.name === "recoveryKey"
  const errors = () => props.form.shownErrors(props.name)
  const errorId = () => `${props.name}-error`

  return (
    <Field>
      <FieldLabel for={props.name} required>
        {recovery() ? t("Recovery key") : t("Username")}
      </FieldLabel>
      <InputGroup>
        <InputGroupAddon>
          {recovery() ? <KeySquareIcon /> : <UserIcon />}
        </InputGroupAddon>
        <InputGroupInput
          id={props.name}
          type="text"
          autocapitalize="none"
          autocomplete={recovery() ? "off" : "username"}
          autocorrect="off"
          spellcheck={false}
          placeholder={props.placeholder}
          class={recovery() ? "font-mono" : undefined}
          value={props.form.values[props.name]}
          onInput={(event) =>
            props.form.setValue(props.name, event.currentTarget.value)
          }
          onBlur={() => props.form.blur(props.name)}
          aria-invalid={errors()?.length ? "true" : undefined}
          aria-describedby={errors()?.length ? errorId() : undefined}
          aria-required="true"
          disabled={props.form.isSubmitting()}
        />
      </InputGroup>
      <FieldError id={errorId()} errors={errors()} />
    </Field>
  )
}

export function PasskeyForm(props: {
  form: Pick<
    Form<{ username: string }>,
    "handleSubmit" | "canSubmit" | "isSubmitting"
  >
  children: JSX.Element
  submit: JSX.Element
}) {
  return (
    <form onSubmit={props.form.handleSubmit} class="flex flex-col gap-3.5">
      {props.children}
      <Button
        type="submit"
        variant="primary"
        size="lg"
        class="w-full"
        disabled={!props.form.canSubmit()}
      >
        <Show
          when={!props.form.isSubmitting()}
          fallback={t("Waiting for authenticator…")}
        >
          <KeyRoundIcon class="size-4" />
          {props.submit}
        </Show>
      </Button>
    </form>
  )
}
