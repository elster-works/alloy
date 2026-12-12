import { Show } from "solid-js"

import { apiUrl } from "@/api/client"
import { t } from "@/i18n"
import { startBrowserDownload } from "@/lib/browser-download"
import type { ClipRow } from "@/lib/clip-queries"
import { DropdownMenuItem } from "@/ui/components/dropdown-menu"
import { DownloadIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

export function clipBrowserDownloadActionSupported(
  row: Pick<ClipRow, "status" | "playbackContentType">,
): boolean {
  return row.status === "ready" && Boolean(row.playbackContentType)
}

/** Starts the browser download of a clip's file; toasts when it can't. */
export function startClipDownload(clipId: string): void {
  const started = startBrowserDownload(
    apiUrl("downloadClip", { path: { clipId } }),
  )
  if (!started) toast.error(t("Couldn't start download"))
}

/** Downloads the clip's file through the browser, for clip action menus. */
export function ClipBrowserDownloadMenuItem(props: { row: ClipRow }) {
  return (
    <Show when={clipBrowserDownloadActionSupported(props.row)}>
      <DropdownMenuItem onSelect={() => startClipDownload(props.row.id)}>
        <DownloadIcon />
        {t("Download")}
      </DropdownMenuItem>
    </Show>
  )
}
