import type { ComponentProps } from "@solidjs/web"
import {
  Tooltip as TooltipPrimitive,
  TooltipArrow as TooltipArrowPrimitive,
  TooltipContent as TooltipContentPrimitive,
} from "@ui-sdk/solid/tooltip"
import { omit } from "solid-js"

import { POPUP_MOTION_CLASS_NAME } from "@/ui/components/popover"
import { cn } from "@/ui/lib/utils"

function TooltipRoot(props: ComponentProps<typeof TooltipPrimitive>) {
  const rest = omit(props, "delay")
  return <TooltipPrimitive delay={props.delay ?? 600} {...rest} />
}

function TooltipContent(
  props: Omit<ComponentProps<typeof TooltipContentPrimitive>, "class"> & {
    class?: string
  },
) {
  const rest = omit(
    props,
    "class",
    "side",
    "sideOffset",
    "align",
    "alignOffset",
    "children",
  )
  return (
    <TooltipContentPrimitive
      side={props.side ?? "top"}
      sideOffset={props.sideOffset ?? 4}
      align={props.align ?? "center"}
      alignOffset={props.alignOffset ?? 0}
      class={cn(
        "z-50 inline-flex w-fit max-w-xs origin-(--transform-origin) items-center gap-1.5 rounded-md bg-foreground px-3 py-1.5 text-xs text-background has-data-[slot=kbd]:pr-1.5 **:data-[slot=kbd]:relative **:data-[slot=kbd]:isolate **:data-[slot=kbd]:z-50 **:data-[slot=kbd]:rounded-sm",
        // UI SDK marks a tooltip that opened at once, while another was open,
        // with `data-instant`; it skips the entrance.
        POPUP_MOTION_CLASS_NAME,
        "data-instant:transition-none",
        props.class,
      )}
      {...rest}
    >
      {props.children}
      <TooltipArrowPrimitive class="bg-foreground fill-foreground z-50 size-2.5 rotate-45 rounded-[2px] data-[side=bottom]:-top-1 data-[side=left]:top-1/2! data-[side=left]:-right-1 data-[side=left]:-translate-y-1/2 data-[side=right]:top-1/2! data-[side=right]:-left-1 data-[side=right]:-translate-y-1/2 data-[side=top]:-bottom-1" />
    </TooltipContentPrimitive>
  )
}

export { TooltipTrigger } from "@ui-sdk/solid/tooltip"
export { TooltipRoot as Tooltip, TooltipContent }
