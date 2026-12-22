import { createSignal } from "solid-js"

import { api, isApiError } from "@/api/client"
import { t } from "@/i18n"
import { invalidateClips } from "@/lib/clip-queries"
import { hideQueueClip } from "@/lib/clip-queue-stream"
import { errorMessage, isAbortError } from "@/lib/error-message"
import { randomId } from "@/lib/random-id"
import { toast } from "@/ui/lib/toast"

import { uploadClipSource } from "./clip-upload"
import type { PublishPayload } from "./new-clip-helpers"
import {
  discardUpload,
  discardUploadQuietly,
  removeReplacedClip,
  reserveUpload,
} from "./upload-flow-runner"
import type { UploadLink } from "./upload-link"

interface UploadDraft {
  title: string
  sizeBytes: number
  prepare: (signal: AbortSignal) => Promise<PublishPayload>
  /** Follows the clip id when the uploader asked for a link to share. */
  link?: UploadLink
}

/**
 * What the server may hold under an upload's clip id: nothing, a reservation
 * it answered with, or either of those while an answer is missing.
 */
type Reservation = "none" | "unknown" | "held"

export interface ActiveUpload {
  clipId: string
  draft: UploadDraft
  abort: AbortController
  status: "preparing" | "initiating" | "uploading" | "finalizing" | "error"
  bytesLoaded: number
  bytesTotal: number
  reservation: Reservation
  /** What stopped the upload. Translate it where it is shown. */
  failure?: unknown
  /** Failed clips this upload started over from. */
  replaces: readonly string[]
  /** Retry a transfer without preparing the file again. */
  payload?: PublishPayload
}

/** Abort reason for uploads that end with their session, not by request. */
const SESSION_ENDED = new DOMException("The session ended", "AbortError")

// The error stays in the queue; the toast only has to be noticed.
const FAILURE_TOAST_MS = 10_000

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

/**
 * Stops an upload and drops it from the queue. Only the transfer is undone:
 * a clip the server already accepted stays.
 */
export function cancelLocalUpload(localId: string) {
  const entry = active.get(localId)
  if (!entry) return
  entry.abort.abort()
  setUpload(localId)
  toast.dismiss(failureToastId(localId))
  entry.draft.link?.cancelled()
  if (entry.status === "initiating") {
    // The reservation is still under way; `runUpload` undoes it when it is
    // answered. Its row can reach the queue before that.
    hideQueueClip(entry.clipId)
  } else if (entry.reservation !== "none") {
    void discardUpload(entry.clipId)
  }
}

/**
 * Settles an upload that failed here although the server saved its clip: the
 * answer to the finalize got lost on the way.
 */
export function settleSavedUpload(localId: string) {
  const entry = active.get(localId)
  if (entry?.status !== "error") return
  for (const clipId of entry.replaces) void removeReplacedClip(clipId)
  setUpload(localId)
  toast.dismiss(failureToastId(localId))
}

/** Ends every upload together with the session it belongs to. */
export function disposeUploads() {
  for (const [localId, entry] of active) {
    entry.abort.abort(SESSION_ENDED)
    toast.dismiss(failureToastId(localId))
    entry.draft.link?.cancelled()
    // `runUpload` undoes a reservation it is still waiting for, and a
    // finalize that was sent has everything it needs to finish.
    if (entry.status === "initiating" || entry.status === "finalizing") continue
    if (entry.reservation !== "none") void discardUploadQuietly(entry.clipId)
  }
  active.clear()
  setActiveUploads(new Map())
}

/** Starts an upload. The queue shows it from here on, failures included. */
export function publishClip(draft: UploadDraft): void {
  const clipId = randomId()
  void runUpload(clipId, {
    clipId,
    draft,
    abort: new AbortController(),
    status: "preparing",
    bytesTotal: draft.sizeBytes,
    bytesLoaded: 0,
    reservation: "none",
    replaces: [],
  })
}

/**
 * Tries a failed upload again. The clip id stays the same at first, so the
 * server can resume what it still holds and a shared link stays valid.
 */
export function retryUpload(localId: string) {
  const entry = active.get(localId)
  if (entry?.status !== "error") return
  toast.dismiss(failureToastId(localId))
  void runUpload(localId, {
    ...entry,
    abort: new AbortController(),
    status: entry.payload ? "initiating" : "preparing",
    bytesLoaded: 0,
    failure: undefined,
  })
}

async function runUpload(localId: string, start: ActiveUpload) {
  const { draft, abort } = start
  const { signal } = abort
  let entry = start
  setUpload(localId, entry)
  const update = (change: Partial<ActiveUpload>) => {
    entry = { ...entry, ...change }
    if (!signal.aborted) setUpload(localId, entry)
  }

  const reserve = async (payload: PublishPayload) => {
    const before = entry.reservation
    update({ reservation: "unknown" })
    try {
      return await reserveUpload(entry.clipId, payload)
    } catch (cause) {
      if (wasRefused(cause)) update({ reservation: before })
      throw cause
    }
  }

  try {
    const payload = entry.payload ?? (await draft.prepare(signal))
    signal.throwIfAborted()
    update({ payload, bytesTotal: payload.sizeBytes, status: "initiating" })

    let created: Awaited<ReturnType<typeof reserveUpload>>
    try {
      created = await reserve(payload)
    } catch (cause) {
      if (signal.aborted || !isApiError(cause, "clip_id_conflict")) throw cause
      // The server resumes a reservation while it is open. A conflict means
      // this id ended up on a failed clip, which can't take an upload again.
      update({
        replaces: [...entry.replaces, entry.clipId],
        clipId: randomId(),
        reservation: "none",
      })
      created = await reserve(payload)
    }
    // Cancellation can race with the reservation. Only its answer tells
    // whether there is a server row to clean up.
    if (signal.aborted) {
      undoReservation(entry.clipId, signal)
      return
    }

    update({ reservation: "held" })
    draft.link?.reserved(entry.clipId)
    // Don't hold the progress update behind refetching the lists.
    window.setTimeout(invalidateClips, 0)

    if (created.status === "pending") {
      if (created.ticket !== null) {
        update({ status: "uploading" })
        await uploadClipSource(
          entry.clipId,
          created.ticket,
          payload.file,
          (bytesLoaded, bytesTotal) => update({ bytesLoaded, bytesTotal }),
          signal,
        )
      }
      signal.throwIfAborted()
      update({ status: "finalizing" })
      await finalizeUpload(entry.clipId, payload)
    }

    if (!signal.aborted) {
      for (const clipId of entry.replaces) void removeReplacedClip(clipId)
      setUpload(localId)
    }
    window.setTimeout(invalidateClips, 0)
  } catch (cause) {
    if (signal.aborted) {
      // Without an answer, the reservation may exist all the same.
      if (entry.status === "initiating" && entry.reservation !== "none")
        undoReservation(entry.clipId, signal)
      return
    }
    if (isAbortError(cause)) {
      cancelLocalUpload(localId)
      return
    }
    if (entry.reservation !== "held") draft.link?.failed()
    update({ status: "error", failure: cause })
    toast.error(t('Couldn\'t upload "{title}"', { title: draft.title }), {
      id: failureToastId(localId),
      description: uploadFailureText(cause),
      duration: FAILURE_TOAST_MS,
      action: { label: t("Retry"), onClick: () => retryUpload(localId) },
    })
  }
}

/** The failure of an upload in the user's language. */
export function uploadFailureText(cause: unknown): string {
  return errorMessage(cause, "Upload failed")
}

function failureToastId(localId: string): string {
  return `upload-failed-${localId}`
}

function undoReservation(clipId: string, signal: AbortSignal) {
  if (signal.reason === SESSION_ENDED) void discardUploadQuietly(clipId)
  else void discardUpload(clipId)
}

/**
 * Whether the server answered and turned the request down. A gateway's own
 * 5xx, like no answer at all, leaves open what the server behind it did.
 */
function wasRefused(cause: unknown): boolean {
  return isApiError(cause) && (cause.status < 500 || cause.status === 507)
}

async function finalizeUpload(
  clipId: string,
  payload: PublishPayload,
): Promise<void> {
  try {
    await api.finalizeClip({ path: { clipId } })
  } catch (cause) {
    if (!isApiError(cause, "clip_state_conflict")) throw cause
    // An earlier finalize got through without its answer. Reserving the same
    // clip again reports its state, and changes nothing once it is saved.
    const clip = await reserveUpload(clipId, payload).catch(() => null)
    if (clip?.status !== "processing" && clip?.status !== "ready") throw cause
  }
}
