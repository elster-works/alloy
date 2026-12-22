import { createMemo } from "solid-js"

import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/ui/components/alert-dialog"
import { AppMain } from "@/ui/components/app-shell"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { CircleAlertIcon } from "@/ui/icons"

import type { WebUploadAction } from "./web-upload-action"

/**
 * Asks what to do with a picked file when the editor's code didn't load. It
 * sits over the page the user picked the file from, and it can't be part of
 * the chunk that is missing.
 */
export function UploadEditorBlockedDialog(props: {
  uploadAction: WebUploadAction
}) {
  // Keeps the last name while the dialog animates out.
  const name = createMemo<string>(
    (previous) => props.uploadAction.blocked?.name ?? previous ?? "",
  )
  return (
    <AlertDialog
      open={props.uploadAction.blocked !== null}
      onOpenChange={(open) => {
        if (!open) props.uploadAction.discard()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t("The editor didn't load")}</AlertDialogTitle>
          <AlertDialogDescription class="break-words">
            {t(
              '"{name}" is still selected. Check your connection and try again.',
              { name: name() },
            )}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={props.uploadAction.picking}>
            {t("Discard")}
          </AlertDialogCancel>
          <AlertDialogAction
            variant="primary"
            disabled={props.uploadAction.picking}
            onClick={() => void props.uploadAction.retryEditor()}
          >
            {props.uploadAction.picking ? t("Loading…") : t("Retry")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/** Takes the editor's place when it stops working with a file selected. */
export function UploadEditorCrash(props: {
  error: unknown
  onRetry: () => void
  onDiscard: () => void
}) {
  return (
    <AppMain class="p-4 md:p-6">
      <div class="mx-auto flex max-w-md flex-col gap-4 pt-10">
        <Callout tone="destructive">
          <CircleAlertIcon />
          <span class="min-w-0 break-words">{errorMessage(props.error)}</span>
        </Callout>
        <div class="flex justify-end gap-2">
          <Button
            type="button"
            variant="ghost"
            onClick={() => props.onDiscard()}
          >
            {t("Discard")}
          </Button>
          <Button
            type="button"
            variant="primary"
            onClick={() => props.onRetry()}
          >
            {t("Retry")}
          </Button>
        </div>
      </div>
    </AppMain>
  )
}
