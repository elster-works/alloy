import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { cva, type VariantProps } from "@/ui/lib/cva"
import { cn, type ClassValue } from "@/ui/lib/utils"

const chipVariants = cva(
  cn(
    "inline-flex h-8 items-center justify-center gap-2 border px-3 text-center align-middle",
    "cursor-pointer text-sm leading-4 font-medium whitespace-nowrap text-foreground-muted select-none",
    "transition-[background-color,border-color,color] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
    "hover:text-foreground data-active:text-foreground",
    "focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-background focus-visible:outline-none",
    "disabled:pointer-events-none disabled:opacity-50",
    "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  ),
  {
    variants: {
      variant: {
        // A hairline gives idle chips an edge, so they read as controls
        // beside the filled active one.
        outline: cn(
          "rounded-full border-border bg-surface",
          "hover:border-border-strong hover:bg-surface-raised",
          "data-active:border-transparent data-active:bg-border-strong data-active:hover:bg-border-strong",
        ),
        // Bare until hovered or chosen, then lit like the sidebar's current
        // item: for toolbars, where an edge on every chip crowds the row.
        ghost: cn(
          "rounded-lg border-transparent bg-transparent",
          "hover:bg-surface-raised",
          "data-active:bg-input data-active:hover:bg-input",
        ),
      },
    },
    defaultVariants: { variant: "outline" },
  },
)

type ChipProps<Tag extends "button" | "a"> = Omit<
  ComponentProps<Tag>,
  "class"
> &
  VariantProps<typeof chipVariants> & {
    class?: ClassValue
  }

export function Chip(props: ChipProps<"button">) {
  return (
    <button
      type="button"
      {...omit(props, "class", "variant")}
      data-slot="chip"
      class={cn(chipVariants({ variant: props.variant }), props.class)}
    />
  )
}

export function ChipLink(props: ChipProps<"a">) {
  return (
    <a
      {...omit(props, "class", "variant")}
      data-slot="chip"
      class={cn(chipVariants({ variant: props.variant }), props.class)}
    />
  )
}
