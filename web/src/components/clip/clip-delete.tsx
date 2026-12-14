import { createSignal, type Accessor } from "solid-js"

import { t } from "@/i18n"
import { deleteClip, type ClipRow } from "@/lib/clip-queries"
import { useDialogAction } from "@/lib/use-action-feedback"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"

export function useClipDelete(options: {
  row: Accessor<ClipRow>
  neighbor?: Accessor<ClipRow | null>
  onDeleted: (neighbor: ClipRow | null) => void
}) {
  const [open, setOpen] = createSignal(false)
  const { pending, error, submit, clearError } = useDialogAction()

  function confirm() {
    submit(async () => {
      // Optimistic removal drops the row, so remember its neighbor first.
      const neighbor = options.neighbor?.() ?? null
      await deleteClip(options.row().id)
      setOpen(false)
      options.onDeleted(neighbor)
    }, t("Couldn't delete clip"))
  }

  return {
    title: () => options.row().title,
    open,
    setOpen,
    openDialog() {
      clearError()
      setOpen(true)
    },
    pending,
    error,
    confirm,
  }
}

export function DeleteClipDialog(props: {
  flow: ReturnType<typeof useClipDelete>
}) {
  return (
    <ConfirmActionDialog
      confirmVariant="destructive"
      open={props.flow.open()}
      onOpenChange={props.flow.setOpen}
      title={t("Delete this clip?")}
      description={t(
        '"{title}" will be removed from the server. This can\'t be undone.',
        { title: props.flow.title() },
      )}
      confirmLabel={t("Delete clip")}
      pendingLabel={t("Deleting...")}
      pending={props.flow.pending()}
      error={props.flow.error()}
      onConfirm={props.flow.confirm}
    />
  )
}
