import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { divSlot, styledProps } from "@/ui/lib/styled"
import { cn } from "@/ui/lib/utils"

const Empty = divSlot(
  "empty",
  "flex w-full min-w-0 flex-1 flex-col items-center justify-center gap-4 rounded-xl border-dashed p-6 text-center text-balance",
)

const EmptyHeader = divSlot(
  "empty-header",
  "flex max-w-sm flex-col items-center gap-2",
)

function EmptyMedia(
  props: ComponentProps<"div"> & { variant?: "default" | "icon" },
) {
  const rest = omit(props, "class", "variant")
  const variant = () => props.variant ?? "default"
  return (
    <div
      data-slot="empty-icon"
      data-variant={variant()}
      class={cn(
        "mb-2 flex shrink-0 items-center justify-center [&_svg]:pointer-events-none [&_svg]:shrink-0",
        variant() === "icon" &&
          "size-10 rounded-lg bg-muted text-foreground [&_svg:not([class*='size-'])]:size-5",
        props.class,
      )}
      {...rest}
    />
  )
}

const EmptyTitle = divSlot(
  "empty-title",
  "font-heading text-sm font-medium tracking-tight",
)

function EmptyDescription(props: ComponentProps<"p">) {
  return (
    <p
      data-slot="empty-description"
      {...styledProps(
        props,
        "text-sm/relaxed text-foreground-muted [&>a]:underline [&>a]:underline-offset-4 [&>a:hover]:text-primary",
      )}
    />
  )
}

const EmptyContent = divSlot(
  "empty-content",
  "flex w-full max-w-sm min-w-0 flex-col items-center gap-2.5 text-sm text-balance",
)

export {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
}
