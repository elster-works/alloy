import type { JSX } from "@solidjs/web"
import { Show, type Component } from "solid-js"

import type { IconProps } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

/** A missing item in a section, or an entire collection awaiting its first item. */
export function SettingsEmpty(props: {
  icon: Component<IconProps>
  title: string
  description?: string
  children?: JSX.Element
  compact?: boolean
}) {
  return (
    <div
      class={cn(
        "border-border bg-surface flex items-center rounded-xl border",
        props.compact
          ? "gap-3 px-4 py-4"
          : "flex-col gap-4 px-5 py-12 text-center md:py-16",
      )}
    >
      <div
        class={cn(
          "bg-accent-soft text-accent grid shrink-0 place-items-center",
          props.compact ? "size-9 rounded-full" : "size-14 rounded-2xl",
        )}
      >
        <props.icon class={props.compact ? "size-4.5" : "size-7"} />
      </div>
      <div class="min-w-0">
        <p
          class={
            props.compact
              ? "text-base font-medium"
              : "text-lg font-semibold tracking-tight"
          }
        >
          {props.title}
        </p>
        <Show when={props.description}>
          <p class="text-foreground-dim mt-1 max-w-sm text-sm leading-5 text-pretty">
            {props.description}
          </p>
        </Show>
      </div>
      {props.children}
    </div>
  )
}
