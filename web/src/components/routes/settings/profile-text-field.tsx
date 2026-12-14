import { Show } from "solid-js"

import type { Form } from "@/lib/form"
import type { ProfileIdentity } from "@/lib/profile-identity"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@/ui/components/field"
import { Input } from "@/ui/components/input"

export function ProfileTextField(props: {
  autoComplete: string
  description?: string
  /** The value is set elsewhere, such as by the sign-in provider. */
  disabled?: boolean
  form: Form<ProfileIdentity>
  name: keyof ProfileIdentity
  label: string
  placeholder?: string
  required?: boolean
}) {
  const errors = () => props.form.shownErrors(props.name)
  const invalid = () => (errors()?.length ?? 0) > 0
  const hintId = () => (props.description ? `${props.name}-hint` : undefined)

  return (
    <Field>
      <FieldLabel
        class="text-base font-medium"
        for={props.name}
        required={props.required ?? false}
      >
        {props.label}
      </FieldLabel>
      <Input
        class="sm:h-10 sm:text-base"
        id={props.name}
        type="text"
        autocomplete={props.autoComplete}
        data-1p-ignore="true"
        autocapitalize="none"
        autocorrect="off"
        spellcheck={false}
        value={props.form.values[props.name]}
        placeholder={props.placeholder}
        onBlur={() => props.form.blur(props.name)}
        onInput={(e) => props.form.setValue(props.name, e.currentTarget.value)}
        disabled={props.disabled || props.form.isSubmitting()}
        aria-invalid={invalid() ? "true" : undefined}
        aria-describedby={invalid() ? `${props.name}-error` : hintId()}
      />
      <Show when={props.description}>
        <FieldDescription
          id={hintId()}
          class="text-foreground-dim text-sm leading-5 [overflow-wrap:anywhere]"
        >
          {props.description}
        </FieldDescription>
      </Show>
      <FieldError id={`${props.name}-error`} errors={errors()} />
    </Field>
  )
}
