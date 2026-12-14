import type { ComponentProps, JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/ui/components/alert-dialog"
import { CircleAlertIcon } from "@/ui/icons"

interface ConfirmActionDialogProps {
  renderTrigger?: ComponentProps<typeof AlertDialogTrigger>["render"]
  open: boolean
  onOpenChange: (open: boolean) => void
  title: JSX.Element
  description: JSX.Element
  confirmLabel: JSX.Element
  pendingLabel: JSX.Element
  pending: boolean
  error?: JSX.Element
  onConfirm: () => void
  children?: JSX.Element
  confirmVariant?: ComponentProps<typeof AlertDialogAction>["variant"]
}

function ConfirmActionDialog(props: ConfirmActionDialogProps) {
  return (
    <AlertDialog
      open={props.open}
      onOpenChange={(next) => {
        // Escape and the backdrop stay live while the action runs; closing then
        // would drop the outcome, including an error the caller still reports.
        if (!next && props.pending) return
        props.onOpenChange(next)
      }}
    >
      <Show when={props.renderTrigger}>
        {(render) => <AlertDialogTrigger render={render()} />}
      </Show>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{props.title}</AlertDialogTitle>
          <AlertDialogDescription>{props.description}</AlertDialogDescription>
        </AlertDialogHeader>
        {props.children}
        <Show when={props.error}>
          <p
            role="alert"
            class="text-destructive flex items-start gap-2 text-sm"
          >
            <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
            <span>{props.error}</span>
          </p>
        </Show>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={props.pending}>
            {t("Cancel")}
          </AlertDialogCancel>
          <AlertDialogAction
            variant={props.confirmVariant}
            onClick={(event) => {
              event.preventDefault()
              props.onConfirm()
            }}
            disabled={props.pending}
          >
            {props.pending
              ? props.pendingLabel
              : props.error
                ? t("Try again")
                : props.confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export { ConfirmActionDialog }
export type { ConfirmActionDialogProps }
