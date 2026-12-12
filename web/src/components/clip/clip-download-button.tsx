import { Show } from "solid-js"

import { apiUrl } from "@/api/client"
import { t } from "@/i18n"
import { startBrowserDownload } from "@/lib/browser-download"
import type { ClipRow } from "@/lib/clip-queries"
import { desktopLibrary } from "@/lib/desktop/active"
import { errorMessage } from "@/lib/error-message"
import { DropdownMenuItem } from "@/ui/components/dropdown-menu"
import { DownloadIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

export function clipBrowserDownloadActionSupported(
  row: Pick<ClipRow, "status" | "playbackContentType">,
): boolean {
  return row.status === "ready" && Boolean(row.playbackContentType)
}

/** Desktop downloads use the host's session and selected server. Only
 * send the clip ID and display metadata, never a renderer-supplied URL. */
export function startClipDownload(row: ClipRow): void {
  const recording = desktopLibrary()
  const clipId = row.id
  if (typeof recording?.downloadClip === "function") {
    void recording
      .downloadClip({
        clipId,
        title: row.title,
        sizeBytes: row.sourceSizeBytes,
        durationMs: row.durationMs,
        width: row.width,
        height: row.height,
        gameName: row.gameRef?.name ?? row.game,
      })
      .then((job) => {
        if (job.status !== "downloading") return
        toast.info(t("Saving to local captures…"), {
          id: "desktop-download-" + clipId,
          description: row.title,
          action:
            typeof recording.cancelClipDownload === "function"
              ? {
                  label: t("Cancel"),
                  onClick: () => {
                    void recording
                      .cancelClipDownload(clipId)
                      .catch((cause) => toast.error(errorMessage(cause)))
                  },
                }
              : undefined,
        })
      })
      .catch((cause) =>
        toast.error(errorMessage(cause, t("Couldn't start download"))),
      )
    return
  }
  const started = startBrowserDownload(
    apiUrl("downloadClip", { path: { clipId } }),
  )
  if (!started) toast.error(t("Couldn't start download"))
}

/** Download action shared by clip menus. */
export function ClipBrowserDownloadMenuItem(props: { row: ClipRow }) {
  return (
    <Show when={clipBrowserDownloadActionSupported(props.row)}>
      <DropdownMenuItem onSelect={() => startClipDownload(props.row)}>
        <DownloadIcon />
        {typeof desktopLibrary()?.downloadClip === "function"
          ? t("Save to local captures")
          : t("Download")}
      </DropdownMenuItem>
    </Show>
  )
}
