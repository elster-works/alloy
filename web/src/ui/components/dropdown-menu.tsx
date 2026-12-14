import type { ComponentProps } from "@solidjs/web"
import {
  MenuContent,
  MenuItem,
  MenuItemIndicator,
  MenuRadioItem,
  MenuSeparator,
} from "@ui-sdk/solid/menu"
import { omit } from "solid-js"

import {
  POPUP_MOTION_CLASS_NAME,
  resolveAnchor,
  type PopupAnchor,
} from "@/ui/components/popover"
import { CheckIcon } from "@/ui/icons"
import { styledProps } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

function DropdownMenuContent(
  props: WithClass<
    Omit<ComponentProps<typeof MenuContent>, "anchor" | "container">
  > & {
    anchor?: PopupAnchor
    /** Renders the menu into this element, like the player while fullscreen. */
    portalContainer?: ComponentProps<typeof MenuContent>["container"]
  },
) {
  const rest = omit(
    props,
    "class",
    "align",
    "alignOffset",
    "side",
    "sideOffset",
    "anchor",
    "portalContainer",
  )
  return (
    <MenuContent
      align={props.align ?? "start"}
      alignOffset={props.alignOffset ?? 0}
      side={props.side ?? "bottom"}
      sideOffset={props.sideOffset ?? 4}
      anchor={resolveAnchor(props.anchor)}
      container={props.portalContainer}
      class={cn(
        "z-50 max-h-(--available-height) w-(--anchor-width) min-w-[180px] max-md:min-w-48",
        "overflow-x-hidden overflow-y-auto rounded-lg bg-surface-raised p-1 text-foreground",
        "border border-border-strong shadow-md",
        "origin-(--transform-origin)",
        POPUP_MOTION_CLASS_NAME,
        "outline-none",
        props.class,
      )}
      {...rest}
    />
  )
}

/** `onSelect` runs when the item is chosen, by pointer or keyboard. */
function DropdownMenuItem(
  props: WithClass<Omit<ComponentProps<typeof MenuItem>, "onClick">> & {
    variant?: "default" | "destructive"
  },
) {
  const rest = omit(props, "class", "variant")
  return (
    <MenuItem
      data-variant={props.variant ?? "default"}
      destructive={props.variant === "destructive"}
      class={cn(
        "group/dropdown-menu-item relative flex h-8 items-center gap-2.5 rounded-md px-3",
        "cursor-default text-sm leading-4 text-foreground-muted outline-none select-none",
        "data-highlighted:bg-foreground/6 data-highlighted:text-foreground",
        "data-disabled:pointer-events-none data-disabled:opacity-50",
        "data-[variant=destructive]:text-danger",
        "data-[variant=destructive]:data-highlighted:bg-danger-soft data-[variant=destructive]:data-highlighted:text-danger",
        "[&_svg]:pointer-events-none [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-foreground-dim",
        "data-[variant=destructive]:[&_svg]:text-danger",
        "max-md:h-10 max-md:[&_svg]:size-[18px]",
        props.class,
      )}
      {...rest}
    />
  )
}

const CHECK_ITEM_CLASS_NAME = cn(
  "relative flex h-8 cursor-default items-center gap-2.5 rounded-md pr-8 pl-3 text-sm leading-4 text-foreground-muted outline-none select-none",
  "data-highlighted:bg-foreground/6 data-highlighted:text-foreground",
  "data-disabled:pointer-events-none data-disabled:opacity-50",
  "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  "max-md:h-10 max-md:[&_svg:not([class*='size-'])]:size-[18px]",
)

function ItemCheck() {
  return (
    <span
      class="text-accent pointer-events-none absolute right-2 inline-flex items-center justify-center"
      data-name="dropdown-menu-item-indicator"
    >
      <MenuItemIndicator>
        <CheckIcon />
      </MenuItemIndicator>
    </span>
  )
}

function DropdownMenuRadioItem(
  props: WithClass<ComponentProps<typeof MenuRadioItem>>,
) {
  const rest = omit(props, "class", "children")
  return (
    <MenuRadioItem class={cn(CHECK_ITEM_CLASS_NAME, props.class)} {...rest}>
      <ItemCheck />
      {props.children}
    </MenuRadioItem>
  )
}

function DropdownMenuSeparator(
  props: WithClass<ComponentProps<typeof MenuSeparator>>,
) {
  return <MenuSeparator {...styledProps(props, "-mx-1 my-1 h-px bg-border")} />
}

export {
  Menu as DropdownMenu,
  MenuRadioGroup as DropdownMenuRadioGroup,
  MenuTrigger as DropdownMenuTrigger,
} from "@ui-sdk/solid/menu"
export {
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
}
