import type { ComponentProps } from "@solidjs/web"

import { styledProps } from "@/ui/lib/styled"

/**
 * A plain `<label>`: bind it with `for`, or wrap the control. (UI SDK's
 * Label/Field wiring would add aria-labelledby on its own controls only;
 * the design system's controls are plain elements.)
 */
function Label(props: ComponentProps<"label">) {
  return (
    <label
      data-slot="label"
      {...styledProps(
        props,
        "inline-flex items-center gap-2 select-none",
        "text-sm leading-4 font-medium tracking-[-0.01em] text-foreground",
        "group-data-[disabled=true]:pointer-events-none group-data-[disabled=true]:opacity-50",
        "peer-disabled:cursor-not-allowed peer-disabled:opacity-50",
      )}
    />
  )
}

export { Label }
