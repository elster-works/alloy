import { createMemo, type Accessor } from "solid-js"

import { t } from "@/i18n"

import { useUploadQueue } from "./upload-flow-queue-items"
import type { QueueItem } from "./upload-queue-types"

interface UploadQueueSummary {
  /** All visible queue rows, including completed and failed work. */
  items: QueueItem[]
  activeCount: number
  failedCount: number
  /** Whether something is running or failed in a way the user can act on. */
  unsettled: boolean
  label: string
  /**
   * Mean progress (0-100) of the active jobs that report a number, or null
   * when none do yet.
   */
  progress: number | null
}

/**
 * Collapses the app-wide upload/download queue into the compact shape the
 * upload center needs. Null only when the queue has no visible rows.
 */
export function useUploadQueueSummary(): Accessor<UploadQueueSummary | null> {
  const uploadQueue = useUploadQueue()
  return createMemo(() => {
    const queue = uploadQueue()
    if (queue.length === 0) return null

    const active = queue.filter(
      (item) => item.status !== "failed" && item.status !== "finished",
    )
    const failed = queue.filter((item) => item.status === "failed")
    const failedCount = failed.length
    const measured = active
      .map((item) => item.progress)
      .filter((value) => value !== null)

    return {
      items: queue,
      activeCount: active.length,
      failedCount,
      unsettled:
        active.length > 0 ||
        failed.some((item) => item.onRetry || item.onDismiss || item.onDelete),
      label: summaryLabel(active, failedCount),
      progress:
        measured.length > 0
          ? measured.reduce((sum, value) => sum + value, 0) / measured.length
          : null,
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
