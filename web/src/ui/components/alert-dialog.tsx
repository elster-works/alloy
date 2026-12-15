import type { ComponentProps } from "@solidjs/web"
import {
  AlertDialogBackdrop as AlertDialogBackdropPrimitive,
  AlertDialogClose as AlertDialogClosePrimitive,
  AlertDialogContent as AlertDialogContentPrimitive,
  AlertDialogDescription as AlertDialogDescriptionPrimitive,
  AlertDialogTitle as AlertDialogTitlePrimitive,
} from "@ui-sdk/solid/alert-dialog"
import { omit } from "solid-js"

import { Button } from "@/ui/components/button"
import {
  DIALOG_MOTION_CLASS_NAME,
  DIALOG_OVERLAY_CLASS_NAME,
} from "@/ui/components/dialog"
import { divSlot, styledProps } from "@/ui/lib/styled"
import type { WithClass } from "@/ui/lib/utils"

function AlertDialogContent(
  props: WithClass<ComponentProps<typeof AlertDialogContentPrimitive>>,
) {
  return (
    <>
      {/* An alert's backdrop is its own part, so it can't reuse DialogOverlay. */}
      <AlertDialogBackdropPrimitive
        data-name="dialog-overlay"
        class={DIALOG_OVERLAY_CLASS_NAME}
      />
      <AlertDialogContentPrimitive
        {...styledProps(
          props,
          "fixed top-1/2 left-1/2 z-50 grid w-full -translate-x-1/2 -translate-y-1/2 gap-4 rounded-xl border border-border dark:border-border/80 bg-popover p-4 text-popover-foreground shadow-lg dark:shadow-[0_24px_80px_-16px_rgba(0,0,0,0.8)] outline-none max-w-xs sm:max-w-sm",
          "transition-[opacity,scale] data-starting-style:scale-95 data-starting-style:opacity-0 data-ending-style:scale-95 data-ending-style:opacity-0",
          DIALOG_MOTION_CLASS_NAME,
        )}
      />
    </>
  )
}

const AlertDialogHeader = divSlot(
  "alert-dialog-header",
  "grid grid-rows-[auto_1fr] place-items-start gap-1.5 text-left",
)

const AlertDialogFooter = divSlot(
  "alert-dialog-footer",
  "grid grid-cols-2 gap-2 sm:flex sm:flex-row sm:justify-end",
)

function AlertDialogTitle(
  props: WithClass<ComponentProps<typeof AlertDialogTitlePrimitive>>,
) {
  return (
    <AlertDialogTitlePrimitive
      {...styledProps(props, "font-heading text-base font-medium")}
    />
  )
}

function AlertDialogDescription(
  props: WithClass<ComponentProps<typeof AlertDialogDescriptionPrimitive>>,
) {
  return (
    <AlertDialogDescriptionPrimitive
      {...styledProps(
        props,
        "text-sm text-balance text-muted-foreground md:text-pretty *:[a]:underline *:[a]:underline-offset-3 *:[a]:hover:text-foreground",
      )}
    />
  )
}

/**
 * The confirming answer. A plain button: it doesn't close the alert, so the
 * caller closes it once the action is done.
 */
function AlertDialogAction(props: ComponentProps<typeof Button>) {
  return <Button data-slot="alert-dialog-action" {...props} />
}

type ButtonStyleProps = Pick<ComponentProps<typeof Button>, "variant" | "size">

function AlertDialogCancel(
  props: ComponentProps<typeof AlertDialogClosePrimitive> & ButtonStyleProps,
) {
  const rest = omit(props, "variant", "size")
  return (
    <AlertDialogClosePrimitive
      render={(closeProps) => (
        <Button
          {...closeProps}
          variant={props.variant ?? "outline"}
          size={props.size ?? "default"}
        />
      )}
      {...rest}
    />
  )
}

export { AlertDialog, AlertDialogTrigger } from "@ui-sdk/solid/alert-dialog"
export {
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
}
