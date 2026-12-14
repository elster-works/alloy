import { createSignal } from "solid-js"

import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { SettingRow } from "@/ui/components/setting-row"
import { Trash2Icon } from "@/ui/icons"

export function DeleteSettingRow(props: {
  label: string
  description: string
  confirmTitle: string
  confirmDescription: string
  disabled?: boolean
  fallbackError: string
  onConfirm: () => Promise<void>
  onSettled?: () => void
}) {
  const [open, setOpen] = createSignal(false)
  return (
    <SettingRow stack title={props.label} description={props.description}>
      <ConfirmDeleteDialog
        renderTrigger={(triggerProps) => (
          <Button
            {...triggerProps}
            type="button"
            variant="danger"
            size="sm"
            disabled={props.disabled}
          >
            <Trash2Icon />
            {props.label}
          </Button>
        )}
        open={open()}
        onOpenChange={setOpen}
        title={props.confirmTitle}
        description={props.confirmDescription}
        confirmLabel={props.label}
        pendingLabel={t("Deleting...")}
        fallbackError={props.fallbackError}
        onConfirm={props.onConfirm}
        onSettled={props.onSettled}
      />
    </SettingRow>
  )
}
