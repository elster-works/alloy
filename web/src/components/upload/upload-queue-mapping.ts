import type { QueueClip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { clipFailureText } from "@/lib/clip-failure"
import { PRIVACY_BY_VALUE } from "@/lib/clip-fields"
import { clipThumbnailUrl, clipThumbnailSrcSet } from "@/lib/clip-urls"

import { encodeProgress } from "./queue-progress"
import { type ActiveUpload, uploadFailureText } from "./upload-queue-store"
import type { QueueItem } from "./upload-queue-types"

type QueueProgress = Pick<
  QueueItem,
  "status" | "progress" | "label" | "detail" | "privacy"
>

function failed(detail: string): QueueProgress {
  return { status: "failed", label: t("Failed"), detail, progress: 0 }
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
      return failed(uploadFailureText(entry.failure))
  }
}

export function localToQueueItem(entry: ActiveUpload): QueueItem {
  const title = entry.draft.title
  return {
    id: entry.clipId,
    title,
    seed: title,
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
    return failed(clipFailureText(row.failureReason) ?? t("Processing failed"))
  return {
    status: "finished",
    label: PRIVACY_BY_VALUE[row.privacy].label,
    privacy: row.privacy,
    progress: 100,
  }
}

export function serverToQueueItem(row: QueueClip): QueueItem {
  return {
    id: row.id,
    title: row.title,
    phase:
      row.status === "processing" || row.encodeActive ? "processing" : "upload",
    ...serverProgress(row),
    seed: row.gameId ?? row.id,
    thumbUrl: row.hasThumb ? clipThumbnailUrl(row.id, row.thumbVersion) : null,
    thumbSrcSet: row.hasThumb
      ? clipThumbnailSrcSet(row.id, row.thumbVersion)
      : null,
    thumbBlurHash: row.thumbBlurHash,
  }
}
