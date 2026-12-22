import { createMemo, type Accessor } from "solid-js"

import type { QueueClip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import {
  type ClipCapabilities,
  ownClipCapabilities,
} from "@/lib/clip-capabilities"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import { deleteClip, reEncodeClip } from "@/lib/clip-queries"
import { dismissQueueClip } from "@/lib/clip-queue-dismissal-queries"
import { updateUploadQueue, uploadQueue } from "@/lib/clip-queue-stream"
import { copyTextToClipboard } from "@/lib/clipboard"

import { discardUpload } from "./upload-flow-runner"
import { localToQueueItem, serverToQueueItem } from "./upload-queue-mapping"
import {
  activeUploads,
  cancelLocalUpload,
  retryUpload,
} from "./upload-queue-store"
import type { QueueItem } from "./upload-queue-types"

/** Show each clip once, with local uploads first and the server's order after them. */
export function useUploadQueue(): Accessor<QueueItem[]> {
  const openClip = useOpenClipDialog()
  return createMemo(() => {
    const items: QueueItem[] = []
    const can = ownClipCapabilities()
    const server = new Map(uploadQueue().map((row) => [row.id, row]))
    for (const [localId, entry] of activeUploads()) {
      const { clipId, status } = entry
      // The upload that started over stands in for the ones that failed.
      for (const replaced of entry.replaces) server.delete(replaced)
      const row = server.get(clipId)
      // Hand over as soon as processing begins unless bytes are still in
      // flight. Keep a local failure's prepared file available for retry.
      if (
        status !== "uploading" &&
        (row?.status === "processing" || row?.status === "ready")
      )
        continue
      server.delete(clipId)
      const stopped = status === "error"
      const remove = () => cancelLocalUpload(localId)
      items.push({
        ...localToQueueItem(entry),
        onCancel: stopped ? undefined : remove,
        onRetry: stopped ? () => retryUpload(localId) : undefined,
        onDismiss: stopped ? remove : undefined,
        // The server may have kept the failed clip.
        onDelete:
          stopped && row?.status === "failed" && can.delete
            ? async () => {
                await deleteQueueClip(clipId)
                remove()
              }
            : undefined,
      })
    }
    for (const row of server.values()) {
      items.push({
        ...serverToQueueItem(row),
        ...serverActions(row, can, () => openClip(row.id, row.gameSlug)),
      })
    }
    return items
  })
}

type QueueActions = Pick<
  QueueItem,
  "onCancel" | "onOpen" | "onCopyLink" | "onRetry" | "onDismiss" | "onDelete"
>

/** What the account can do with a clip the server lists in its queue. */
function serverActions(
  row: QueueClip,
  can: ClipCapabilities,
  open: () => void,
): QueueActions {
  const { id, status } = row
  // Another tab, or this one before a reload, never finished this upload.
  if (status === "pending")
    return can.upload ? { onCancel: () => void discardUpload(id) } : {}
  // The clip is saved. A run in progress can't be cancelled, only awaited.
  if (status === "processing") return {}

  const shared = status === "ready" && row.privacy !== "private"
  const idle = !row.encodeActive
  const failed = status === "failed" || Boolean(row.failureReason)
  return {
    onOpen: can.read || shared ? open : undefined,
    onCopyLink: shared ? () => copyClipLink(row) : undefined,
    onRetry:
      can.edit && idle && failed ? () => void reEncodeClip(id) : undefined,
    onDismiss:
      can.dismiss && idle ? () => void dismissQueueClip(id) : undefined,
    onDelete: can.delete ? () => deleteQueueClip(id) : undefined,
  }
}

async function deleteQueueClip(clipId: string): Promise<void> {
  await deleteClip(clipId)
  updateUploadQueue((rows) => rows.filter((row) => row.id !== clipId))
}

async function copyClipLink(row: QueueClip): Promise<void> {
  const copied = await copyTextToClipboard(
    absoluteClipHref(row.gameSlug ?? null, row.id, window.location.origin),
    { action: "copy uploaded clip link" },
  )
  if (!copied) throw new Error(t("Couldn't copy link"))
}
