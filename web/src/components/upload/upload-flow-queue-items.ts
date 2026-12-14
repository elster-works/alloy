import { createMemo, type Accessor } from "solid-js"

import type { QueueClip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import { reEncodeClip } from "@/lib/clip-queries"
import { dismissQueueClip } from "@/lib/clip-queue-dismissal-queries"
import { uploadQueue } from "@/lib/clip-queue-stream"
import { copyTextToClipboard } from "@/lib/clipboard"

import { localToQueueItem, serverToQueueItem } from "./upload-queue-mapping"
import {
  activeUploads,
  cancelLocalUpload,
  cancelServerUpload,
  retryUpload,
} from "./upload-queue-store"
import type { QueueItem } from "./upload-queue-types"

/** Show each clip once, with local uploads first and the server's order after them. */
export function useUploadQueue(): Accessor<QueueItem[]> {
  const openClip = useOpenClipDialog()
  return createMemo(() => {
    const items: QueueItem[] = []
    const server = new Map(uploadQueue().map((row) => [row.id, row]))
    for (const [localId, entry] of activeUploads()) {
      const { clipId, status } = entry
      const row = server.get(clipId)
      // Hand over as soon as processing begins unless bytes are still in
      // flight. Keep a local failure's prepared file available for retry.
      if (
        status !== "uploading" &&
        (row?.status === "processing" || row?.status === "ready")
      )
        continue
      server.delete(clipId)
      items.push({
        ...localToQueueItem(entry),
        onCancel:
          status !== "error" ? () => cancelLocalUpload(localId) : undefined,
        onRetry: status === "error" ? () => retryUpload(localId) : undefined,
      })
    }
    for (const row of server.values()) {
      const item = serverToQueueItem(row)
      const { id, status, encodeActive } = row
      const canOpen = status === "ready" || status === "failed"
      items.push({
        ...item,
        onCancel: canOpen ? undefined : () => void cancelServerUpload(id),
        onOpen: canOpen ? () => openClip(id, row.gameSlug) : undefined,
        onCopyLink: status === "ready" ? () => copyClipLink(row) : undefined,
        onRetry:
          item.status === "failed" && !encodeActive
            ? () => void reEncodeClip(id)
            : undefined,
        onDismiss:
          canOpen && !encodeActive
            ? () => void dismissQueueClip(id)
            : undefined,
      })
    }
    return items
  })
}

async function copyClipLink(row: QueueClip): Promise<void> {
  const copied = await copyTextToClipboard(
    absoluteClipHref(row.gameSlug ?? null, row.id, window.location.origin),
    { action: "copy uploaded clip link" },
  )
  if (!copied) throw new Error(t("Couldn't copy link"))
}
