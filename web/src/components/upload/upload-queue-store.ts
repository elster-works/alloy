import { createSignal } from "solid-js"

import { api, isApiError } from "@/api/client"
import { invalidateClipCaches, invalidateClips } from "@/lib/clip-queries"
import { removeUploadQueueClip } from "@/lib/clip-queue-stream"
import { isAbortError } from "@/lib/error-message"
import { randomId } from "@/lib/random-id"

import { uploadClipSource } from "./clip-upload"
import type { PublishPayload } from "./new-clip-helpers"
import { deleteUploadClipBestEffort, reserveUpload } from "./upload-flow-runner"

interface UploadDraft {
  title: string
  sizeBytes: number
  prepare: (signal: AbortSignal) => Promise<PublishPayload>
}

export interface ActiveUpload {
  clipId: string
  draft: UploadDraft
  abort: AbortController
  status: "preparing" | "initiating" | "uploading" | "finalizing" | "error"
  bytesLoaded: number
  bytesTotal: number
  errorMessage?: string
  serverClipCreated?: boolean
  /** Retry a transfer without preparing the file again. */
  payload?: PublishPayload
}

// Actions can follow one another in the same tick. Keep the latest entries
// here and publish immutable snapshots to readers.
const active = new Map<string, ActiveUpload>()
const [activeUploads, setActiveUploads] = createSignal<
  ReadonlyMap<string, ActiveUpload>
>(new Map(), { ownedWrite: true })
export { activeUploads }

function setUpload(localId: string, entry?: ActiveUpload) {
  if (entry) active.set(localId, entry)
  else if (!active.delete(localId)) return
  setActiveUploads(new Map(active))
}

export async function cancelServerUpload(clipId: string) {
  removeUploadQueueClip(clipId)
  if (await deleteUploadClipBestEffort(clipId, "upload cancel")) {
    invalidateClipCaches()
  }
}

export function cancelLocalUpload(localId: string) {
  const entry = active.get(localId)
  if (!entry) return
  entry.abort.abort()
  setUpload(localId)
  // A local id doesn't belong to this upload until createClip succeeds.
  if (entry.serverClipCreated) void cancelServerUpload(entry.clipId)
}

export function disposeUploads() {
  for (const entry of active.values()) {
    entry.abort.abort()
    if (entry.status === "uploading") {
      void cancelServerUpload(entry.clipId)
    }
  }
  active.clear()
  setActiveUploads(new Map())
}

/** Reserve a client id now, so the editor can close and share a link immediately. */
export function publishClip(draft: UploadDraft): string {
  const clipId = randomId()
  void runUpload(clipId, draft)
  return clipId
}

export function retryUpload(localId: string) {
  const entry = active.get(localId)
  if (entry?.status !== "error") return
  // Keep the clip id and dedupKey so createClip resumes any parts already
  // staged on the server (and copied unlisted links stay valid).
  void runUpload(localId, entry.draft, entry.payload, entry.serverClipCreated)
}

async function finalizeUpload(clipId: string): Promise<void> {
  try {
    await api.finalizeClip({ path: { clipId } })
  } catch (cause) {
    if (!isApiError(cause, "clip_state_conflict")) throw cause
    const clip = await api.getClip({ path: { clipId } })
    if (clip.status !== "processing" && clip.status !== "ready") throw cause
  }
}

async function runUpload(
  localId: string,
  draft: UploadDraft,
  prepared?: PublishPayload,
  serverClipCreated = false,
) {
  const dedupKey = `web:${localId}`
  const abort = new AbortController()
  const { signal } = abort
  let entry: ActiveUpload = {
    clipId: localId,
    draft,
    abort,
    status: prepared ? "initiating" : "preparing",
    bytesTotal: draft.sizeBytes,
    bytesLoaded: 0,
    serverClipCreated,
    payload: prepared,
  }
  setUpload(localId, entry)
  const update = (change: Partial<ActiveUpload>) => {
    entry = { ...entry, ...change }
    if (!signal.aborted) setUpload(localId, entry)
  }

  try {
    const payload = prepared ?? (await draft.prepare(signal))
    signal.throwIfAborted()
    update({ payload, bytesTotal: payload.sizeBytes, status: "initiating" })
    const created = await reserveUpload(localId, dedupKey, payload)
    // Cancellation can race with the reservation. Only a successful
    // response lets us clean up the new server row.
    if (signal.aborted) {
      void cancelServerUpload(created.clipId)
      return
    }

    update({ clipId: created.clipId, serverClipCreated: true })
    // Don't hold the progress update behind refetching the lists.
    window.setTimeout(invalidateClips, 0)

    if (created.status === "pending") {
      if (created.ticket !== null) {
        update({ status: "uploading" })
        await uploadClipSource(
          created.clipId,
          created.ticket,
          payload.file,
          (bytesLoaded, bytesTotal) => update({ bytesLoaded, bytesTotal }),
          signal,
        )
      }
      signal.throwIfAborted()
      update({ status: "finalizing" })
      await finalizeUpload(created.clipId)
    }

    if (!signal.aborted) setUpload(localId)
    window.setTimeout(invalidateClips, 0)
  } catch (cause) {
    if (signal.aborted) return
    if (isAbortError(cause)) {
      cancelLocalUpload(localId)
      return
    }
    update({
      status: "error",
      errorMessage: cause instanceof Error ? cause.message : "Upload failed",
    })
  }
}
