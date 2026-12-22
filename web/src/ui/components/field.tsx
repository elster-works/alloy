import type { ComponentProps } from "@solidjs/web"
import { children, createMemo, For, omit, Show } from "solid-js"

import { t } from "@/i18n"
import { messageFromUnknown } from "@/lib/error-message"
import { Label } from "@/ui/components/label"
import { styledProps } from "@/ui/lib/styled"
import { cn } from "@/ui/lib/utils"

function FieldRequiredMarker() {
  return (
    <>
      <span
        aria-hidden="true"
        data-slot="field-required-marker"
        class="text-foreground-muted group-has-[:user-invalid]/field:text-destructive group-has-[[aria-invalid=true]]/field:text-destructive group-data-[invalid=true]/field:text-destructive font-semibold transition-colors"
      >
        {"*"}
      </span>
      <span class="sr-only">{t("required")}</span>
    </>
  )
}

/**
 * Plain markup: label a control with `for`/`id` and mark the field invalid
 * with `data-invalid="true"`.
 */
function Field(props: ComponentProps<"div">) {
  return (
    <div
      role="group"
      data-slot="field"
      {...styledProps(
        props,
        "group/field flex w-full flex-col gap-2 data-[invalid=true]:text-destructive [&>.sr-only]:w-auto",
        // Not a popup: a select's list renders in place, in the top layer, and
        // would stretch to the viewport.
        "[&>:where(:not([popover]))]:w-full",
      )}
    />
  )
}

function FieldLabel(
  props: ComponentProps<typeof Label> & {
    required?: boolean
  },
) {
  const rest = omit(props, "class", "children", "required")
  return (
    <Label
      data-slot="field-label"
      class={cn(
        "group/field-label peer/field-label flex w-fit items-center gap-2.5 leading-tight group-has-[:user-invalid]/field:text-destructive group-has-[[aria-invalid=true]]/field:text-destructive group-data-[disabled=true]/field:opacity-50 group-data-[invalid=true]/field:text-destructive has-data-checked:border-primary/30 has-data-checked:bg-primary/5 has-[>[data-slot=field]]:rounded-lg has-[>[data-slot=field]]:border has-[>[data-slot=field]]:border-border *:data-[slot=field]:p-3 dark:has-data-checked:border-primary/20 dark:has-data-checked:bg-primary/10",
        "has-[>[data-slot=field]]:w-full has-[>[data-slot=field]]:flex-col",
        props.class,
      )}
      {...rest}
    >
      <span class="flex min-w-0 items-baseline gap-0.5">
        <span class="min-w-0">{props.children}</span>
        <Show when={props.required}>
          <FieldRequiredMarker />
        </Show>
      </span>
    </Label>
  )
}

/**
 * The visible label of a field made of several controls, which no single
 * `for` can bind. Name the field's group with it:
 * `<Field aria-labelledby={id}><FieldTitle id={id}>…</FieldTitle>…</Field>`.
 */
function FieldTitle(props: ComponentProps<"span">) {
  return (
    <span
      data-slot="field-title"
      {...styledProps(
        props,
        "text-sm leading-tight font-medium tracking-[-0.01em] text-foreground",
      )}
    />
  )
}

function FieldDescription(props: ComponentProps<"p">) {
  return (
    <p
      data-slot="field-description"
      {...styledProps(
        props,
        "text-left text-sm leading-relaxed font-normal text-foreground-muted group-has-data-horizontal/field:text-balance [[data-variant=legend]+&]:-mt-1.5",
        "last:mt-0 nth-last-2:-mt-1",
        "[&>a]:underline [&>a]:underline-offset-4 [&>a:hover]:text-primary",
      )}
    />
  )
}

/**
 * Shows its children, or else the distinct messages of `errors` (anything
 * `messageFromUnknown` reads: strings, Errors, `{ message }`): one as text,
 * several as a list. Renders nothing when there is neither.
 */
function FieldError(
  props: ComponentProps<"div"> & {
    errors?: Array<unknown>
  },
) {
  const rest = omit(props, "class", "children", "errors")
  const content = children(() => props.children)
  const messages = createMemo(() => {
    const unique = new Set<string>()
    for (const error of props.errors ?? []) {
      const message = messageFromUnknown(error)
      if (message) unique.add(message)
    }
    return [...unique]
  })

  return (
    <Show when={content() || messages().length > 0}>
      <div
        role="alert"
        data-slot="field-error"
        class={cn(
          "text-sm leading-normal font-medium text-destructive",
          props.class,
        )}
        {...rest}
      >
        <Show when={!content()} fallback={content()}>
          <Show when={messages().length > 1} fallback={messages()[0]}>
            <ul class="ml-4 flex list-disc flex-col gap-1">
              <For each={messages()}>{(message) => <li>{message}</li>}</For>
            </ul>
          </Show>
        </Show>
      </div>
    </Show>
  )
}

export { Field, FieldDescription, FieldError, FieldLabel, FieldTitle }
