import { omit } from "solid-js"

import { useDialogAction } from "@/lib/use-action-feedback"
import {
  ConfirmActionDialog,
  type ConfirmActionDialogProps,
} from "@/ui/components/confirm-action-dialog"

type ConfirmDeleteDialogProps = Omit<
  ConfirmActionDialogProps,
  "confirmVariant" | "pending" | "error" | "onConfirm"
> & {
  busy?: boolean
  onConfirm: () => Promise<void>
  fallbackError: string
  onSettled?: () => void
}

/** A single request owns the dialog until it succeeds or offers a retry. */
export function ConfirmDeleteDialog(props: ConfirmDeleteDialogProps) {
  const { pending, error, submit, clearError } = useDialogAction()
  const rest = omit(
    props,
    "busy",
    "onConfirm",
    "fallbackError",
    "onSettled",
    "onOpenChange",
  )
  function confirm() {
    submit(
      async () => {
        await props.onConfirm()
        props.onOpenChange(false)
      },
      props.fallbackError,
      props.onSettled,
    )
  }

  return (
    <ConfirmActionDialog
      {...rest}
      confirmVariant="destructive"
      pending={props.busy || pending()}
      error={error()}
      onConfirm={confirm}
      onOpenChange={(open) => {
        if (!open) clearError()
        props.onOpenChange(open)
      }}
    />
  )
}
