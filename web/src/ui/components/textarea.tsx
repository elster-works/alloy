import type { ComponentProps } from "@solidjs/web"

import { fieldControlClassName } from "@/ui/lib/field-control"
import { styledProps } from "@/ui/lib/styled"

function Textarea(props: ComponentProps<"textarea">) {
  return (
    <textarea
      data-slot="textarea"
      {...styledProps(
        props,
        fieldControlClassName,
        "flex field-sizing-content min-h-24 w-full px-3.5 py-3 text-base leading-relaxed placeholder:text-muted-foreground disabled:bg-input/50",
      )}
    />
  )
}

export { Textarea }
