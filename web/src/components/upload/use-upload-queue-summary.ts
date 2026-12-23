import { createMemo, type Accessor } from "solid-js"

import { t } from "@/i18n"

import { useUploadQueue } from "./upload-flow-queue-items"
import type { QueueItem } from "./upload-queue-types"

interface UploadQueueSummary {
  /** All visible queue rows, including completed and failed work. */
  items: QueueItem[]
  /** The clip that stands for the queue: running, else failed, else newest. */
  lead: QueueItem
  /** How many more are running, or failed, like the lead. */
  others: number
  /** Whether something is running or failed in a way the user can act on. */
  unsettled: boolean
  label: string
}

/**
 * Collapses the app-wide upload/download queue into the compact shape the
 * upload center needs. Null only when the queue has no visible rows.
 */
export function useUploadQueueSummary(): Accessor<UploadQueueSummary | null> {
  const uploadQueue = useUploadQueue()
  return createMemo(() => {
    const queue = uploadQueue()
    const [newest] = queue
    if (!newest) return null

    const active = queue.filter(
      (item) => item.status !== "failed" && item.status !== "finished",
    )
    const failed = queue.filter((item) => item.status === "failed")
    // A clip that is moving says more than one that waits its turn.
    const lead =
      active.find((item) => item.status === "uploading") ??
      active[0] ??
      failed[0] ??
      newest

    return {
      items: queue,
      lead,
      others: Math.max(0, (active.length || failed.length) - 1),
      unsettled:
        active.length > 0 ||
        failed.some((item) => item.onRetry || item.onDismiss || item.onDelete),
      label: summaryLabel(active, failed.length),
    }
  })
}

function summaryLabel(active: QueueItem[], failedCount: number): string {
  if (active.length === 0 && failedCount > 0) {
    return t("{count} failed", { count: failedCount })
  }
  if (active.length === 0) return t("No active jobs")
  if (active.every((item) => item.phase === "processing"))
    return t("Processing…")
  return t("Uploading…")
}
