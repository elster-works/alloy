import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { cva, type VariantProps } from "@/ui/lib/cva"
import { styledProps } from "@/ui/lib/styled"
import { cn, type ClassValue } from "@/ui/lib/utils"

const badgeVariants = cva(
  cn(
    "group/badge inline-flex h-5 items-center gap-1.5 px-2",
    "overflow-hidden rounded-md border whitespace-nowrap",
    // Plain text for real words ("You", "Disabled", queue names).
    "font-sans text-xs font-medium",
    "transition-colors",
    "focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:outline-none",
    "[&>svg]:pointer-events-none [&>svg]:size-2.5",
  ),
  {
    variants: {
      variant: {
        default: "border-border bg-surface-raised text-foreground-muted",
        accent: "border-accent-border bg-accent-soft text-accent",
        danger: "border-danger/40 bg-danger-soft text-danger",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  },
)

type BadgeProps = Omit<ComponentProps<"span">, "class"> &
  VariantProps<typeof badgeVariants> & {
    class?: ClassValue
  }

function Badge(props: BadgeProps) {
  const rest = omit(props, "class", "variant")
  return (
    <span
      data-slot="badge"
      data-variant={props.variant ?? "default"}
      class={cn(badgeVariants({ variant: props.variant }), props.class)}
      {...rest}
    />
  )
}

function NumberBadge(props: ComponentProps<"span">) {
  return (
    <span
      {...styledProps(
        props,
        "bg-surface-raised text-foreground inline-flex h-5 min-w-5 items-center justify-center rounded-full border-2 border-background px-1 text-xs font-semibold leading-none tabular-nums",
      )}
    />
  )
}

export { Badge, NumberBadge }
