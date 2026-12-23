import type { ComponentProps, JSX } from "@solidjs/web"
import { createEffect, createUniqueId, merge, omit, Show } from "solid-js"

import { t } from "@/i18n"
import { codePointLength } from "@/lib/text-length"
import { FieldError } from "@/ui/components/field"
import { Input } from "@/ui/components/input"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/ui/components/input-group"
import { mergeRefs } from "@/ui/lib/merge-refs"
import { cn } from "@/ui/lib/utils"

function LimitCounter(props: { current: number; max: number }) {
  return (
    <span
      class={cn(
        "text-xs font-semibold tabular-nums",
        props.current > props.max
          ? "text-destructive"
          : "text-foreground-muted",
      )}
      aria-hidden="true"
    >
      {props.current}/{props.max}
    </span>
  )
}

type LimitedInputProps = Omit<
  ComponentProps<typeof Input>,
  "maxlength" | "value"
> & {
  value: string
  /** Longest value the API accepts, in Unicode code points. */
  maxCharacters?: number
  /** Shows a live `current/max` counter. */
  counter?: boolean
}

/**
 * A text input for a value with a length limit. The API counts Unicode code
 * points; `maxlength` counts UTF-16 units, so it cuts emoji names the server
 * takes. A longer value stays as typed, with the reason below the input, and
 * keeps its form from submitting as `required` does. A form that saves
 * without a native submit has to check the length itself.
 *
 * Controlled like any input: pass `value` and write it back from `onInput`.
 */
function LimitedInput(props: LimitedInputProps): JSX.Element {
  const problemId = createUniqueId()
  let input: HTMLInputElement | undefined
  const length = () => codePointLength(props.value)
  const problem = () =>
    props.maxCharacters !== undefined && length() > props.maxCharacters
      ? t("Use at most {count} characters.", { count: props.maxCharacters })
      : null
  createEffect(problem, (message) => input?.setCustomValidity(message ?? ""))

  const rest = omit(props, "class", "ref", "maxCharacters", "counter")
  const inputProps = merge(rest, {
    ref: mergeRefs<HTMLInputElement>(
      (element) => {
        input = element
      },
      // Set once, as the element mounts.
      (element) => mergeRefs(props.ref)(element),
    ),
    get "aria-invalid"() {
      return problem() ? "true" : props["aria-invalid"]
    },
    get "aria-describedby"() {
      return problem() ? problemId : props["aria-describedby"]
    },
  })

  return (
    <>
      <Show
        when={props.counter && props.maxCharacters}
        fallback={<Input {...inputProps} class={props.class} />}
      >
        {(max) => (
          <InputGroup>
            <InputGroupInput
              {...inputProps}
              class={cn("px-3 pr-0", props.class)}
            />
            <InputGroupAddon
              align="inline-end"
              class="pointer-events-none pl-2"
            >
              <LimitCounter current={length()} max={max()} />
            </InputGroupAddon>
          </InputGroup>
        )}
      </Show>
      <FieldError id={problemId}>{problem()}</FieldError>
    </>
  )
}

export { LimitedInput }
