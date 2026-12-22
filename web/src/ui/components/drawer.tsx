import type { ComponentProps } from "@solidjs/web"
import {
  Drawer as DrawerPrimitive,
  DrawerBackdrop as DrawerBackdropPrimitive,
  DrawerContent as DrawerContentPrimitive,
  DrawerDescription as DrawerDescriptionPrimitive,
  DrawerTitle as DrawerTitlePrimitive,
} from "@ui-sdk/solid/drawer"
import { omit } from "solid-js"

import {
  MODAL_FOOTER_BUTTON_CLASS_NAME,
  MODAL_OVERLAY_CLASS_NAME,
} from "@/ui/lib/modal"
import { divSlot, styledProps } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

/** A sheet that rises from the bottom edge and swipes down to close. */
function DrawerRoot(props: ComponentProps<typeof DrawerPrimitive>) {
  return <DrawerPrimitive side="bottom" {...props} />
}

/**
 * The grab bar at the top of the sheet. Decorative: the whole sheet takes
 * the swipe, so this isn't UI SDK's snap-point `DrawerHandle` button.
 */
const DrawerHandle = divSlot(
  "drawer-handle",
  "mx-auto mt-2 mb-1 h-1 w-10 shrink-0 rounded-full bg-border-strong",
)

/** UI SDK fades the backdrop with the sheet's position, so it has no motion classes. */
function DrawerOverlay(
  props: WithClass<ComponentProps<typeof DrawerBackdropPrimitive>>,
) {
  return (
    <DrawerBackdropPrimitive
      data-name="drawer-overlay"
      {...styledProps(props, "fixed inset-0 z-50", MODAL_OVERLAY_CLASS_NAME)}
    />
  )
}

/**
 * `container` renders the sheet into another element, like the player while
 * it is fullscreen, so the sheet shows above it.
 *
 * UI SDK places the sheet in its own full-screen viewport and slides it with
 * `translate`: a margin here would push the sheet off the bottom edge.
 */
function DrawerContent(
  props: WithClass<ComponentProps<typeof DrawerContentPrimitive>>,
) {
  const rest = omit(props, "class")
  return (
    <>
      <DrawerOverlay />
      <DrawerContentPrimitive
        class={cn(
          "group/drawer-content flex h-auto max-h-[92dvh] w-full flex-col overflow-hidden rounded-t-lg border-t bg-background",
          props.class,
        )}
        {...rest}
      />
    </>
  )
}

const DrawerFooter = divSlot(
  "drawer-footer",
  "mt-auto flex flex-col gap-2 p-4",
  MODAL_FOOTER_BUTTON_CLASS_NAME,
)

function DrawerTitle(
  props: WithClass<ComponentProps<typeof DrawerTitlePrimitive>>,
) {
  return (
    <DrawerTitlePrimitive
      {...styledProps(props, "font-semibold text-foreground")}
    />
  )
}

function DrawerDescription(
  props: WithClass<ComponentProps<typeof DrawerDescriptionPrimitive>>,
) {
  return (
    <DrawerDescriptionPrimitive
      {...styledProps(props, "text-sm text-muted-foreground")}
    />
  )
}

export { DrawerClose, DrawerTrigger } from "@ui-sdk/solid/drawer"
export {
  DrawerRoot as Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHandle,
  DrawerTitle,
}
