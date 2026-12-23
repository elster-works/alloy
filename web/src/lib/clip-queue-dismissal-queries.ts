import { api } from "@/api/client"
import { t } from "@/i18n"
import { toast } from "@/ui/lib/toast"

import { hideQueueClip, updateUploadQueue } from "./clip-queue-stream"
import { errorMessage } from "./error-message"

/**
 * Hides a clip from the upload queue. It leaves the local queue at once and
 * comes back when the server refuses. One that is pending, processing or
 * encoding by then also comes back, until the server removes it when it goes
 * idle. Toasts a failure and resolves whether it worked; never rejects.
 */
export async function dismissQueueClip(clipId: string): Promise<boolean> {
  const show = hideQueueClip(clipId)
  try {
    await api.dismissClipFromQueue({ path: { clipId } })
  } catch (cause) {
    show()
    toast.error(errorMessage(cause, t("Couldn't remove from queue")))
    return false
  }
  updateUploadQueue((rows) =>
    rows.filter(
      (row) =>
        row.id !== clipId ||
        row.status === "pending" ||
        row.status === "processing" ||
        row.encodeActive,
    ),
  )
  show()
  return true
}
