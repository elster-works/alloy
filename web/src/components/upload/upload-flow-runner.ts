import { api } from "@/api/client"
import { clientLogger } from "@/lib/client-log"

import type { PublishPayload } from "./new-clip-helpers"

export async function deleteUploadClipBestEffort(
  clipId: string,
  reason: string,
): Promise<boolean> {
  try {
    await api.deleteClip({ path: { clipId } })
    return true
  } catch (cause) {
    clientLogger.warn(
      `[upload] Failed to delete clip ${clipId} after ${reason}.`,
      cause,
    )
    return false
  }
}

export function reserveUpload(
  clientClipId: string,
  dedupKey: string,
  payload: PublishPayload,
) {
  const image = payload.contentType.startsWith("image/")
  return api.createClip({
    body: {
      clientClipId,
      dedupKey,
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
