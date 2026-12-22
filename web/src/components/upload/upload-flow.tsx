import { createEffect, onSettled, Show } from "solid-js"

import { invalidateClipCaches, invalidateClips } from "@/lib/clip-queries"
import { uploadQueue, useUploadQueueStream } from "@/lib/clip-queue-stream"
import { currentSession } from "@/lib/session"
import { useBeforeUnload } from "@/ui/hooks/use-event-listener"

import {
  activeUploads,
  disposeUploads,
  settleSavedUpload,
} from "./upload-queue-store"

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

  // Seed from the initial SSE snapshot silently so connecting on boot does
  // not trigger a redundant full-app cache invalidation; invalidate only when
  // a clip newly reaches ready or gains a thumbnail afterwards.
  const ready = new Set<string>()
  const thumbnails = new Set<string>()
  let seeded = false
  createEffect(uploadQueue, (rows) => {
    if (!seeded) {
      if (rows.length > 0) seeded = true
      for (const row of rows) {
        if (row.hasThumb) thumbnails.add(row.id)
        if (row.status === "ready") ready.add(row.id)
      }
      return
    }
    const beforeReady = ready.size
    const beforeThumbnails = thumbnails.size
    for (const row of rows) {
      if (row.hasThumb) thumbnails.add(row.id)
      if (row.status === "ready") ready.add(row.id)
    }
    if (ready.size !== beforeReady) invalidateClipCaches()
    else if (thumbnails.size !== beforeThumbnails) invalidateClips()
  })

  createEffect(
    () => {
      const saved = new Set<string>()
      for (const row of uploadQueue()) {
        if (row.status === "processing" || row.status === "ready")
          saved.add(row.id)
      }
      return [...activeUploads()]
        .filter(([, { status, clipId }]) => {
          return status === "error" && saved.has(clipId)
        })
        .map(([localId]) => localId)
    },
    (localIds) => localIds.forEach(settleSavedUpload),
  )

  useBeforeUnload(() => {
    for (const entry of activeUploads().values()) {
      if (entry.status !== "error") return true
    }
    return false
  })

  return null
}
