import type { ComponentProps, JSX } from "@solidjs/web"
import {
  Select as SelectPrimitive,
  SelectContent as SelectContentPrimitive,
  SelectItem as SelectItemPrimitive,
  SelectItemIndicator,
  SelectList,
  SelectScrollDownArrow,
  SelectScrollUpArrow,
  SelectTrigger as SelectTriggerPrimitive,
  SelectValue as SelectValuePrimitive,
} from "@ui-sdk/solid/select"
import { omit } from "solid-js"

import { POPUP_MOTION_CLASS_NAME } from "@/ui/components/popover"
import { CheckIcon, ChevronDownIcon, ChevronUpIcon } from "@/ui/icons"
import { fieldControlClassName } from "@/ui/lib/field-control"
import { styledProps } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

const SelectRoot = SelectPrimitive

function SelectValue(
  props: WithClass<ComponentProps<typeof SelectValuePrimitive>>,
) {
  return (
    <SelectValuePrimitive
      {...styledProps(props, "flex flex-1 items-center text-left leading-4")}
    />
  )
}

function SelectTrigger(
  props: WithClass<ComponentProps<typeof SelectTriggerPrimitive>> & {
    size?: "sm" | "default"
  },
) {
  const rest = omit(props, "class", "size", "children")
  return (
    <SelectTriggerPrimitive
      data-size={props.size ?? "default"}
      class={cn(
        fieldControlClassName,
        "flex w-fit items-center justify-between gap-1.5 py-1.5 pr-2.5 pl-3 text-base whitespace-nowrap select-none data-placeholder:text-muted-foreground data-[size=default]:h-9 data-[size=sm]:h-8 data-[size=sm]:rounded-lg *:data-[slot=select-value]:line-clamp-1 *:data-[slot=select-value]:flex *:data-[slot=select-value]:items-center *:data-[slot=select-value]:gap-1.5 sm:text-sm data-[size=default]:sm:h-8 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        props.class,
      )}
      {...rest}
    >
      {props.children}
      <ChevronDownIcon class="text-muted-foreground pointer-events-none size-4" />
    </SelectTriggerPrimitive>
  )
}

function SelectContent(
  props: WithClass<ComponentProps<typeof SelectContentPrimitive>>,
) {
  const rest = omit(
    props,
    "class",
    "children",
    "side",
    "sideOffset",
    "align",
    "alignOffset",
    "alignItemWithTrigger",
  )
  const alignItemWithTrigger = () => props.alignItemWithTrigger ?? true
  return (
    <SelectContentPrimitive
      side={props.side ?? "bottom"}
      sideOffset={props.sideOffset ?? 4}
      align={props.align ?? "center"}
      alignOffset={props.alignOffset ?? 0}
      alignItemWithTrigger={alignItemWithTrigger()}
      data-align-trigger={String(alignItemWithTrigger())}
      class={cn(
        "relative isolate z-50 flex max-h-(--available-height) w-(--anchor-width) min-w-36 origin-(--transform-origin) flex-col overflow-x-hidden overflow-y-auto rounded-lg bg-popover text-popover-foreground shadow-md ring-1 ring-foreground/10",
        POPUP_MOTION_CLASS_NAME,
        // Over the trigger, the list replaces it in place rather than growing
        // out of it.
        "data-[align-trigger=true]:transition-none",
        props.class,
      )}
      {...rest}
    >
      <SelectScrollUpArrow
        class={cn(
          "sticky top-0 z-10 flex w-full shrink-0 cursor-default items-center justify-center bg-popover py-1 [&_svg:not([class*='size-'])]:size-4",
        )}
      >
        <ChevronUpIcon />
      </SelectScrollUpArrow>
      <SelectList>{props.children}</SelectList>
      <SelectScrollDownArrow
        class={cn(
          "sticky bottom-0 z-10 flex w-full shrink-0 cursor-default items-center justify-center bg-popover py-1 [&_svg:not([class*='size-'])]:size-4",
        )}
      >
        <ChevronDownIcon />
      </SelectScrollDownArrow>
    </SelectContentPrimitive>
  )
}

function SelectItem(
  props: WithClass<
    Omit<ComponentProps<typeof SelectItemPrimitive>, "children">
  > & { children?: JSX.Element },
) {
  const rest = omit(props, "class", "children")
  return (
    <SelectItemPrimitive
      class={cn(
        "relative flex min-h-8 w-full cursor-default items-center gap-2 rounded-md py-1.5 pr-9 pl-3 text-sm leading-4 outline-hidden select-none",
        "focus:bg-accent focus:text-accent-foreground",
        "data-highlighted:bg-accent data-highlighted:text-accent-foreground",
        "not-data-[variant=destructive]:focus:**:text-accent-foreground not-data-[variant=destructive]:data-highlighted:**:text-accent-foreground",
        "data-disabled:pointer-events-none data-disabled:opacity-50",
        "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        "*:[span]:last:flex *:[span]:last:items-center *:[span]:last:gap-2",
        props.class,
      )}
      {...rest}
    >
      <span
        data-name="select-item-text"
        class="flex flex-1 shrink-0 items-center gap-2 leading-4 whitespace-nowrap"
      >
        {props.children}
      </span>
      <SelectItemIndicator class="pointer-events-none absolute right-2.5 flex size-4 items-center justify-center">
        <CheckIcon class="pointer-events-none" />
      </SelectItemIndicator>
    </SelectItemPrimitive>
  )
}

export {
  SelectRoot as Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
}
