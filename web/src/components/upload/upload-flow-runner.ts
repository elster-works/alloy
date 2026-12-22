import { api, isApiError } from "@/api/client"
import { t } from "@/i18n"
import { clientLogger } from "@/lib/client-log"
import { ownClipCapabilities } from "@/lib/clip-capabilities"
import { deleteClip, invalidateClipCaches } from "@/lib/clip-queries"
import { dismissQueueClip } from "@/lib/clip-queue-dismissal-queries"
import { hideQueueClip, queueClip } from "@/lib/clip-queue-stream"
import { errorMessage } from "@/lib/error-message"
import { toast } from "@/ui/lib/toast"

import type { PublishPayload } from "./new-clip-helpers"

/**
 * Cancels an upload on the server and takes its row out of the queue. The
 * server only removes a clip that is still pending. Anything saved meanwhile
 * stays, and its row comes back with the reason.
 */
export async function discardUpload(clipId: string): Promise<void> {
  const show = hideQueueClip(clipId)
  try {
    await api.discardClipUpload({ path: { clipId } })
  } catch (cause) {
    if (isGone(cause)) return
    if (!isApiError(cause, "clip_state_conflict")) {
      show()
      toast.error(errorMessage(cause, t("Couldn't cancel the upload")))
      return
    }
    if (queueClip(clipId)?.status === "failed") {
      // The server gave up on it first, so only its queue entry is left. An
      // account that can't dismiss entries stops seeing it in this tab.
      if (ownClipCapabilities().dismiss) await dismissQueueClip(clipId)
      return
    }
    show()
    toast.info(t("The upload had already finished, so the clip was kept."))
    return
  }
  invalidateClipCaches()
}

/** The same cancel for uploads nobody is watching any more. */
export async function discardUploadQuietly(clipId: string): Promise<void> {
  try {
    await api.discardClipUpload({ path: { clipId } })
  } catch (cause) {
    if (isGone(cause) || isApiError(cause, "clip_state_conflict")) return
    clientLogger.warn(`[upload] Failed to discard clip ${clipId}.`, cause)
  }
}

function isGone(cause: unknown): boolean {
  return isApiError(cause) && cause.status === 404
}

/**
 * Removes the failed clip a restarted upload replaced. Call it once the
 * replacement is stored, so that nothing the failed clip might still hold is
 * lost with it.
 */
export async function removeReplacedClip(clipId: string): Promise<void> {
  const show = hideQueueClip(clipId)
  const can = ownClipCapabilities()
  if (queueClip(clipId)?.status !== "failed") {
    show()
    return
  }
  if (can.delete) {
    try {
      await deleteClip(clipId)
    } catch (cause) {
      show()
      clientLogger.warn(`[upload] Failed to remove clip ${clipId}.`, cause)
    }
    return
  }
  if (can.dismiss) await dismissQueueClip(clipId)
}

export function reserveUpload(clipId: string, payload: PublishPayload) {
  const image = payload.contentType.startsWith("image/")
  return api.createClip({
    body: {
      clientClipId: clipId,
      // The same id and key resume an upload the server still holds.
      dedupKey: `web:${clipId}`,
      contentType: payload.contentType,
      sizeBytes: payload.sizeBytes,
      title: payload.title,
      description: payload.description ?? undefined,
      gameId: payload.gameId,
      privacy: payload.privacy,
      deferRenditions:
        payload.privacy === "private" && !image && payload.trimStartMs == null
          ? true
          : undefined,
      mentionedUserIds:
        payload.mentionedUserIds.length > 0
          ? payload.mentionedUserIds
          : undefined,
      tags: payload.tags.length > 0 ? payload.tags : undefined,
      width: payload.width,
      height: payload.height,
      durationMs: image
        ? undefined
        : Math.max(1, Math.round(payload.durationMs)),
      trimStartMs: image ? undefined : payload.trimStartMs,
      trimEndMs: image ? undefined : payload.trimEndMs,
    },
  })
}
