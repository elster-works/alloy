import { revalidate } from "@solidjs/router"
import { createSignal } from "solid-js"

import { api, apiUrl } from "@/api/client"
import { StorageQuota } from "@/components/storage-quota"
import { t } from "@/i18n"
import { startBrowserDownload } from "@/lib/browser-download"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { DownloadIcon, Trash2Icon } from "@/ui/icons"

/** Deletes in batches until the server reports none left. */
async function deleteAllClips() {
  let hasMore = true
  while (hasMore) {
    const result = await api.deleteMyClips()
    if (result.deleted === 0) break
    hasMore = result.hasMore
  }
}

function DownloadClipsRow() {
  const [failed, setFailed] = createSignal(false)

  function onDownloadAllClips() {
    const started = startBrowserDownload(apiUrl("downloadMyClipsArchive"), {
      rel: "noopener",
    })
    setFailed(!started)
  }

  return (
    <SettingRow
      title={t("Download clips")}
      hint={t("Zip archive of your original files.")}
    >
      <FeedbackButton
        type="button"
        variant="secondary"
        size="sm"
        state={failed() ? "error" : "idle"}
        errorLabel={t("Try again")}
        onClick={onDownloadAllClips}
      >
        <DownloadIcon />
        {t("Download")}
      </FeedbackButton>
    </SettingRow>
  )
}

function DeleteClipsRow() {
  const [deleteOpen, setDeleteOpen] = createSignal(false)
  const [pending, setPending] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)

  async function remove() {
    if (pending()) return
    setPending(true)
    setError(null)
    try {
      await deleteAllClips()
      setDeleteOpen(false)
    } catch (cause) {
      setError(errorMessage(cause, t("Couldn't delete clips")))
    } finally {
      setPending(false)
      // Batches that finished before a failure are gone too, so every clip
      // read is stale either way.
      revalidate()
    }
  }

  return (
    <SettingRow
      title={t("Delete clips")}
      description={t(
        "Permanently removes every clip you uploaded. This can't be undone.",
      )}
    >
      <>
        <Button
          type="button"
          variant="danger"
          size="sm"
          onClick={() => setDeleteOpen(true)}
        >
          <Trash2Icon />
          {t("Delete clips")}
        </Button>
        <ConfirmDeleteDialog
          open={deleteOpen()}
          onOpenChange={(open) => {
            setDeleteOpen(open)
            if (!open) setError(null)
          }}
          title={t("Delete all clips?")}
          description={t("This permanently removes every clip you uploaded.")}
          confirmLabel={t("Delete clips")}
          pendingLabel={t("Deleting...")}
          pending={pending()}
          error={error() ?? undefined}
          onConfirm={() => void remove()}
        />
      </>
    </SettingRow>
  )
}

export function StorageUsageCard() {
  return <StorageQuota class="py-0" />
}

export function ClipDataCard() {
  return (
    <SettingRows>
      <DownloadClipsRow />
      <DeleteClipsRow />
    </SettingRows>
  )
}
