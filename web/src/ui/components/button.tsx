import type { ComponentProps } from "@solidjs/web"
import { Button as ButtonPrimitive } from "@ui-sdk/solid/button"
import { createEffect, createSignal, omit } from "solid-js"

import { buttonVariants } from "@/ui/lib/button-variants"
import type { VariantProps } from "@/ui/lib/cva"
import { mergeRefs } from "@/ui/lib/merge-refs"
import { cn, type WithClass } from "@/ui/lib/utils"

type FormValidityControl = Element & {
  readonly validity: ValidityState
  readonly willValidate: boolean
}

function isFormValidityControl(
  control: Element,
): control is FormValidityControl {
  return "validity" in control && "willValidate" in control
}

function hasInvalidFormControl(form: HTMLFormElement) {
  for (const control of Array.from(form.elements)) {
    if (
      control &&
      isFormValidityControl(control) &&
      control.willValidate &&
      !control.validity.valid
    ) {
      return true
    }
  }

  return false
}

/**
 * Whether the form a submit button belongs to has an invalid control, so
 * the button can stay disabled until the form would submit.
 */
function useSubmitButtonValidity(
  button: () => HTMLButtonElement | undefined,
  enabled: () => boolean,
) {
  const [formInvalid, setFormInvalid] = createSignal(false)

  createEffect(enabled, (on) => {
    const form = on ? button()?.form : null
    if (!form) return

    const update = () => {
      setFormInvalid(hasInvalidFormControl(form))
    }
    // `reset` fires before the controls are restored, so re-read validity in
    // a later task, once the reset has finished.
    let resetTimer: number | undefined
    const updateAfterReset = () => {
      window.clearTimeout(resetTimer)
      resetTimer = window.setTimeout(update)
    }

    update()
    const listeners = new AbortController()
    const { signal } = listeners
    form.addEventListener("input", update, { signal })
    form.addEventListener("change", update, { signal })
    form.addEventListener("reset", updateAfterReset, { signal })
    form.addEventListener("invalid", update, { signal, capture: true })

    const observer = new MutationObserver(update)
    observer.observe(form, {
      attributes: true,
      childList: true,
      subtree: true,
      attributeFilter: [
        // Set along with a custom validity, which has no attribute itself.
        "aria-invalid",
        "disabled",
        "max",
        "maxlength",
        "min",
        "minlength",
        "pattern",
        "required",
        "type",
        "value",
      ],
    })

    return () => {
      listeners.abort()
      window.clearTimeout(resetTimer)
      observer.disconnect()
      setFormInvalid(false)
    }
  })

  return formInvalid
}

type ButtonProps = WithClass<ComponentProps<typeof ButtonPrimitive>> &
  VariantProps<typeof buttonVariants>

/**
 * UI SDK's Button: `render` swaps the element (a link keeps its link
 * semantics), `focusableWhenDisabled` keeps a disabled button in the tab
 * order, and an `onClick` that returns a Promise marks it pending
 * (`data-pending`, `aria-busy`) until it settles.
 */
function ButtonRoot(props: ButtonProps) {
  const rest = omit(
    props,
    "class",
    "disabled",
    "ref",
    "type",
    "variant",
    "size",
  )
  let button: HTMLButtonElement | undefined
  const formInvalid = useSubmitButtonValidity(
    () => button,
    () => props.type === "submit",
  )

  return (
    <ButtonPrimitive
      data-variant={props.variant ?? "primary"}
      ref={mergeRefs<HTMLButtonElement>((element) => {
        button = element
      }, props.ref)}
      type={props.type ?? (props.render ? undefined : "button")}
      disabled={props.disabled || formInvalid()}
      class={cn(
        buttonVariants({
          variant: props.variant,
          size: props.size,
          class: props.class,
        }),
      )}
      {...rest}
    />
  )
}

export { ButtonRoot as Button }
