import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { cn, type ClassValue } from "@/ui/lib/utils"

const chipClassName = cn(
  "inline-flex h-8 items-center justify-center gap-2 px-3 text-center align-middle",
  // A hairline gives idle chips an edge, so they read as controls beside
  // the filled active one.
  "rounded-full border border-border bg-surface",
  "cursor-pointer text-sm leading-4 font-medium whitespace-nowrap text-foreground-muted select-none",
  "transition-[background-color,border-color,color] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
  "hover:border-border-strong hover:bg-surface-raised hover:text-foreground",
  "data-active:border-transparent data-active:bg-border-strong data-active:text-foreground data-active:hover:bg-border-strong",
  "focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-background focus-visible:outline-none",
  "disabled:pointer-events-none disabled:opacity-50",
  "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
)

type ChipProps<Tag extends "button" | "a"> = Omit<
  ComponentProps<Tag>,
  "class"
> & {
  class?: ClassValue
}

export function Chip(props: ChipProps<"button">) {
  return (
    <button
      type="button"
      {...omit(props, "class")}
      data-slot="chip"
      class={cn(chipClassName, props.class)}
    />
  )
}

export function ChipLink(props: ChipProps<"a">) {
  return (
    <a
      {...omit(props, "class")}
      data-slot="chip"
      class={cn(chipClassName, props.class)}
    />
  )
}
