import type { ComponentProps } from "@solidjs/web"
import { merge, omit } from "solid-js"

import { cn, type ClassValue } from "@/ui/lib/utils"

/** A plain div with a named slot and overridable default classes. */
export function divSlot(name: string, ...base: ClassValue[]) {
  return function Slot(props: ComponentProps<"div">) {
    const rest = omit(props, "class")
    return <div data-slot={name} class={cn(base, props.class)} {...rest} />
  }
}

/** Keep the caller’s props reactive, including later changes to class. */
export function styledProps<P extends { class?: ClassValue }>(
  props: P,
  ...base: ClassValue[]
) {
  return merge(props, {
    get class() {
      return cn(base, props.class)
    },
  })
}
