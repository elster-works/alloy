import { createEffect, onSettled, Show } from "solid-js"

import { invalidateClipCaches, invalidateClips } from "@/lib/clip-queries"
import { uploadQueue, useUploadQueueStream } from "@/lib/clip-queue-stream"
import { currentSession } from "@/lib/session"
import { useBeforeUnload } from "@/ui/hooks/use-event-listener"

import { activeUploads, disposeUploads } from "./upload-queue-store"

export function UploadFlow() {
  return (
    <Show when={currentSession() !== null}>
      <AuthedUploadFlow />
    </Show>
  )
}

function AuthedUploadFlow() {
  useUploadQueueStream()
  onSettled(() => disposeUploads)

  // Refetch each thumbnail and publication only once per session, even
  // when the queue stream reconnects and sends a fresh snapshot.
  const ready = new Set<string>()
  const thumbnails = new Set<string>()
  createEffect(uploadQueue, (rows) => {
    const beforeReady = ready.size
    const beforeThumbnails = thumbnails.size
    for (const row of rows) {
      if (row.hasThumb) thumbnails.add(row.id)
      if (row.status === "ready") ready.add(row.id)
    }
    if (ready.size !== beforeReady) invalidateClipCaches()
    else if (thumbnails.size !== beforeThumbnails) invalidateClips()
  })

  useBeforeUnload(() => {
    for (const entry of activeUploads().values()) {
      if (entry.status !== "error") return true
    }
    return false
  })

  return null
}
