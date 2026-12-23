import { Dynamic } from "@solidjs/web"
import { createUniqueId, For, type Component } from "solid-js"

import type { IconProps } from "@/ui/icons"
import { fieldControlTransitionClassName } from "@/ui/lib/field-control"
import { cn } from "@/ui/lib/utils"

interface SegmentedControlOption<Value extends string> {
  value: Value
  label: string
  icon: Component<IconProps>
}

/**
 * One choice out of a few that fit in a row, all of them in view. Native
 * radio buttons cover the segments, so the arrow keys work as in any group.
 */
export function SegmentedControl<Value extends string>(props: {
  label: string
  options: readonly SegmentedControlOption<Value>[]
  value: Value
  onChange: (value: Value) => void
  disabled?: boolean
}) {
  const name = createUniqueId()
  return (
    <div
      role="radiogroup"
      aria-label={props.label}
      data-slot="segmented-control"
      class={cn(
        "flex h-9 w-full gap-0.5 rounded-lg border border-border-strong bg-input p-0.5 sm:h-8",
        props.disabled && "opacity-50",
      )}
    >
      <For each={props.options} keyed={(option) => option.value}>
        {(option) => (
          <label
            class={cn(
              // Segments grow from the width of their text, so a long
              // translation takes room from the short ones.
              "text-foreground-muted relative flex min-w-0 flex-auto items-center justify-center gap-1.5 rounded-md px-1.5 text-sm leading-4 font-medium select-none",
              fieldControlTransitionClassName,
              "has-checked:bg-border-strong has-checked:text-foreground",
              "has-focus-visible:ring-ring has-focus-visible:ring-2",
              !props.disabled && "hover:text-foreground",
            )}
          >
            <input
              type="radio"
              name={name}
              value={option().value}
              checked={props.value === option().value}
              disabled={props.disabled}
              onChange={() => props.onChange(option().value)}
              class="absolute inset-0 m-0 cursor-pointer appearance-none rounded-md opacity-0 disabled:cursor-not-allowed"
            />
            <Dynamic
              component={option().icon}
              aria-hidden="true"
              class="size-3.5 shrink-0"
            />
            <span class="truncate">{option().label}</span>
          </label>
        )}
      </For>
    </div>
  )
}
