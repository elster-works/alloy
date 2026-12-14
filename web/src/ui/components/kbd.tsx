import type { ComponentProps } from "@solidjs/web"

import { styledProps } from "@/ui/lib/styled"

/** Monospaced key cap for keyboard shortcut hints. */
function Kbd(props: ComponentProps<"kbd">) {
  return (
    <kbd
      data-slot="kbd"
      {...styledProps(
        props,
        "pointer-events-none inline-flex h-5 min-w-5 items-center justify-center px-1",
        "rounded-md border border-border bg-surface-raised",
        "font-sans text-2xs leading-3 font-medium text-foreground-muted select-none",
        "[&_svg:not([class*='size-'])]:size-3",
      )}
    />
  )
}

export { Kbd }
