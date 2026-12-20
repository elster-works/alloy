import type { QueueClip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { clipThumbnailUrl, clipThumbnailSrcSet } from "@/lib/clip-urls"
import { stableHue } from "@/lib/contracts"

import { encodeProgress } from "./queue-progress"
import type { ActiveUpload } from "./upload-queue-store"
import type { QueueItem } from "./upload-queue-types"

type QueueProgress = Pick<QueueItem, "status" | "progress" | "label" | "detail">

function failed(reason?: string | null): QueueProgress {
  return {
    status: "failed",
    label: t("Failed"),
    detail: reason ?? t("Upload failed"),
    progress: 0,
  }
}

function localProgress(entry: ActiveUpload): QueueProgress {
  switch (entry.status) {
    case "preparing":
      return { status: "preparing", label: t("Preparing…"), progress: null }
    case "initiating":
      return { status: "queued", label: t("Reserving slot…"), progress: null }
    case "uploading":
      // 100% means all bytes were sent. The next phase waits for the server.
      return {
        status: "uploading",
        label: t("Uploading"),
        progress:
          entry.bytesTotal > 0
            ? Math.min(
                100,
                Math.floor((entry.bytesLoaded / entry.bytesTotal) * 100),
              )
            : 0,
      }
    case "finalizing":
      return { status: "uploading", label: t("Uploaded"), progress: null }
    case "error":
      return failed(entry.errorMessage)
  }
}

export function localToQueueItem(entry: ActiveUpload): QueueItem {
  const title = entry.draft.title
  return {
    id: entry.clipId,
    title,
    hue: stableHue(title),
    phase: "upload",
    ...localProgress(entry),
  }
}

function serverProgress(row: QueueClip): QueueProgress {
  if (row.status === "pending") {
    return { status: "queued", label: t("Awaiting upload"), progress: null }
  }
  // Existing playback stays ready throughout a background re-encode.
  if (
    row.status === "processing" ||
    (row.status === "ready" && row.encodeActive)
  ) {
    const { progress, label } = encodeProgress(row)
    return { status: "uploading", label, progress: progress || null }
  }
  if (row.status === "failed" || row.failureReason)
    return failed(row.failureReason)
  return { status: "published", label: t("Published"), progress: 100 }
}

export function serverToQueueItem(row: QueueClip): QueueItem {
  return {
    id: row.id,
    title: row.title,
    phase:
      row.status === "processing" || row.encodeActive ? "processing" : "upload",
    ...serverProgress(row),
    hue: stableHue(row.gameId ?? row.id),
    thumbUrl: row.hasThumb ? clipThumbnailUrl(row.id, row.thumbVersion) : null,
    thumbSrcSet: row.hasThumb
      ? clipThumbnailSrcSet(row.id, row.thumbVersion)
      : null,
    thumbBlurHash: row.thumbBlurHash,
  }
}
