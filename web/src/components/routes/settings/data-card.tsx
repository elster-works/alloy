import { revalidate } from "@solidjs/router"
import { createSignal } from "solid-js"

import { api, apiUrl } from "@/api/client"
import { t } from "@/i18n"
import { startBrowserDownload } from "@/lib/browser-download"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { DownloadIcon } from "@/ui/icons"

import { DeleteSettingRow } from "./delete-setting-row"

/** Deletes in batches until the server reports none left. */
async function deleteAllClips() {
  for (;;) {
    const { deleted, hasMore } = await api.deleteMyClips()
    if (!hasMore || deleted === 0) return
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
      stack
      title={t("Download clips")}
      description={t("Zip archive of your original files.")}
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

export function ClipDataCard() {
  return (
    <SettingRows>
      <DownloadClipsRow />
      <DeleteSettingRow
        label={t("Delete clips")}
        description={t(
          "Permanently removes every clip you uploaded. This can't be undone.",
        )}
        confirmTitle={t("Delete all clips?")}
        confirmDescription={t(
          "This permanently removes every clip you uploaded.",
        )}
        fallbackError={t("Couldn't delete clips")}
        onConfirm={deleteAllClips}
        // A failure can follow successful batches, so refresh after either outcome.
        onSettled={() => revalidate()}
      />
    </SettingRows>
  )
}
