import type { ComponentProps } from "@solidjs/web"
import type { Anchor } from "@ui-sdk/core"
import {
  PopoverContent as PopoverContentPrimitive,
  PopoverTitle as PopoverTitlePrimitive,
} from "@ui-sdk/solid/popover"
import { omit } from "solid-js"

import { divSlot, styledProps } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

/**
 * Menu, select, popover and tooltip timing: the shared fast duration and
 * ease-out curve, so small popups answer the click without a lag. They fade
 * and zoom from 95%, and slide in 8px from the side they open on. UI SDK
 * keeps the popup mounted until the exit transition finishes.
 */
const POPUP_MOTION_CLASS_NAME = cn(
  "transition-[opacity,scale,translate] duration-[var(--duration-fast)] ease-[var(--ease-out)] motion-reduce:transition-none",
  "data-starting-style:scale-95 data-starting-style:opacity-0 data-ending-style:scale-95 data-ending-style:opacity-0",
  "data-starting-style:data-[side=bottom]:-translate-y-2 data-starting-style:data-[side=top]:translate-y-2 data-starting-style:data-[side=left]:translate-x-2 data-starting-style:data-[side=right]:-translate-x-2",
)

/**
 * What a popup can be positioned against: UI SDK's anchors (an element, a
 * point, anything with `getBoundingClientRect()`, or a CSS selector), or a
 * function that finds the element when the popup measures, as the app's
 * corner anchors do.
 */
type PopupAnchor = Anchor | string | (() => Element | null | undefined) | null

const EMPTY_RECT = { x: 0, y: 0, width: 0, height: 0 }

function resolveAnchor(
  anchor: PopupAnchor | undefined,
): Anchor | string | null | undefined {
  if (typeof anchor !== "function") return anchor
  return {
    getBoundingClientRect: () =>
      anchor()?.getBoundingClientRect() ?? EMPTY_RECT,
  }
}

type PopoverContentProps = WithClass<
  Omit<ComponentProps<typeof PopoverContentPrimitive>, "anchor" | "container">
> & {
  anchor?: PopupAnchor
  /** Renders the popup into this element, like the player while fullscreen. */
  portalContainer?: ComponentProps<typeof PopoverContentPrimitive>["container"]
}

function PopoverContent(props: PopoverContentProps) {
  const rest = omit(
    props,
    "class",
    "align",
    "alignOffset",
    "anchor",
    "portalContainer",
    "side",
    "sideOffset",
  )
  return (
    <PopoverContentPrimitive
      align={props.align ?? "center"}
      alignOffset={props.alignOffset ?? 0}
      anchor={resolveAnchor(props.anchor)}
      container={props.portalContainer}
      side={props.side ?? "bottom"}
      sideOffset={props.sideOffset ?? 4}
      class={cn(
        "z-50 flex w-72 origin-(--transform-origin) flex-col gap-2.5 rounded-lg bg-popover p-2.5 text-sm text-popover-foreground shadow-md ring-1 ring-foreground/10 outline-hidden",
        POPUP_MOTION_CLASS_NAME,
        props.class,
      )}
      {...rest}
    />
  )
}

const PopoverHeader = divSlot(
  "popover-header",
  "border-border flex min-h-10 shrink-0 items-center justify-between gap-3 border-b px-3 py-1.5 text-sm",
)

function PopoverTitle(
  props: WithClass<ComponentProps<typeof PopoverTitlePrimitive>>,
) {
  return <PopoverTitlePrimitive {...styledProps(props, "font-medium")} />
}

export { Popover, PopoverTrigger } from "@ui-sdk/solid/popover"
export { PopoverContent, PopoverHeader, PopoverTitle }
export { POPUP_MOTION_CLASS_NAME, resolveAnchor }
export type { PopupAnchor }
