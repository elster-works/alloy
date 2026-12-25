import { createEffect, onSettled, Show } from "solid-js"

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
