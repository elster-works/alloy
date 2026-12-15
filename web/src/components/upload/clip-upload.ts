import {
  api,
  ApiError,
  apiErrorFromResponse,
  apiUrl,
  isApiError,
} from "@/api/client"
import type { UploadTicket } from "@/api/schema.gen"
import { isAbortError } from "@/lib/error-message"

/**
 * The source transfer of the v1 upload protocol (see `createClip` in
 * api/openapi.yaml): numbered parts with `uploadClipPart`, then
 * `completeClipUpload`.
 *
 * Parts go through `XMLHttpRequest` because `fetch` cannot report upload
 * progress portably; non-2xx answers become the same `ApiError` the typed
 * client throws.
 */

const UPLOAD_TIMEOUT_GRACE_MS = 30_000
const MIN_UPLOAD_TIMEOUT_MS = 30_000
// Each part and the completion request get this many tries on one ticket
// before the upload fails; transient errors back off 1s, then 2s.
const UPLOAD_REQUEST_ATTEMPTS = 3
const UPLOAD_RETRY_BASE_DELAY_MS = 1_000
// The spec allows parts in parallel. A few at once keeps the connection busy
// between parts without starving the rest of the page.
const PARALLEL_PARTS = 3

/** A network failure or timeout that never produced an HTTP response. */
class UploadTransportError extends Error {
  constructor(message: string) {
    super(message)
    this.name = "UploadTransportError"
  }
}

function abortError(): DOMException {
  return new DOMException("Upload aborted", "AbortError")
}

/**
 * Sends any missing parts of `body` for `clipId` using `ticket`, then
 * completes the upload. Parts already listed in `ticket.uploadedParts` are
 * skipped and counted toward initial progress so retries resume in place.
 * Staged parts are only cancelled on an explicit user abort; transient
 * failures leave the ticket open so a retry can resume.
 */
export async function uploadClipSource(
  clipId: string,
  ticket: UploadTicket,
  body: Blob,
  onProgress: (loaded: number, total: number) => void,
  signal: AbortSignal = new AbortController().signal,
): Promise<void> {
  const chunkSize = ticket.chunkSizeBytes
  const partCount = Math.max(1, Math.ceil(body.size / chunkSize))
  const expiresAtMs = Date.parse(ticket.expiresAt)
  const uploaded = new Set(ticket.uploadedParts)
  const missing: number[] = []
  let loaded = 0
  for (let index = 0; index < partCount; index += 1) {
    const start = index * chunkSize
    const end = Math.min(start + chunkSize, body.size)
    if (uploaded.has(index + 1)) {
      loaded += end - start
    } else {
      missing.push(index)
    }
  }
  if (loaded > 0) onProgress(loaded, body.size)

  // One part failing for good stops the others still in flight.
  const parts = new AbortController()
  const stopParts = () => parts.abort()
  signal.addEventListener("abort", stopParts, { once: true })

  let completed = false
  try {
    if (signal.aborted) throw abortError()
    let cursor = 0
    const worker = async () => {
      while (cursor < missing.length) {
        const index = missing[cursor]!
        cursor += 1
        const start = index * chunkSize
        const end = Math.min(start + chunkSize, body.size)
        const chunk = body.slice(start, end)
        const url = apiUrl("uploadClipPart", {
          path: { clipId, partNumber: index + 1 },
        })
        // Keep only this part's contribution to the total. Resending it
        // replaces the old bytes, so reset its contribution on each try.
        let previous = 0
        const report = (bytes: number) => {
          loaded += bytes - previous
          previous = bytes
          onProgress(loaded, body.size)
        }
        await withTransientRetry(() => {
          report(0)
          return uploadPart(url, chunk, expiresAtMs, report, parts.signal)
        }, parts.signal)
        report(chunk.size)
      }
    }
    if (missing.length > 0) {
      const workers = Array.from(
        { length: Math.min(PARALLEL_PARTS, missing.length) },
        () =>
          worker().catch((cause: unknown) => {
            stopParts()
            throw cause
          }),
      )
      const results = await Promise.allSettled(workers)
      if (signal.aborted) throw abortError()
      // Report the first real failure, not the aborts it caused in siblings.
      const failures = results.flatMap((result) =>
        result.status === "rejected" ? [result.reason] : [],
      )
      const failure =
        failures.find((cause) => !isAbortError(cause)) ?? failures[0]
      if (failures.length > 0) throw failure
    }

    await withTransientRetry(
      () => api.completeClipUpload({ path: { clipId }, signal }),
      signal,
    )
    completed = true
    onProgress(body.size, body.size)
  } catch (cause) {
    // Only discard staged parts when the user explicitly aborted; on failure,
    // keep the open ticket so Retry can resume missing parts via dedupKey.
    if (!completed && signal.aborted) void cancelUploadTicket(clipId)
    throw cause
  } finally {
    signal.removeEventListener("abort", stopParts)
  }
}

async function uploadPart(
  url: string,
  body: Blob,
  expiresAtMs: number,
  onProgress: (loaded: number) => void,
  signal: AbortSignal,
): Promise<void> {
  if (signal.aborted) throw abortError()
  const xhr = new XMLHttpRequest()
  const abort = () => xhr.abort()
  try {
    // Same origin, so the session cookie goes along without withCredentials.
    xhr.open("PUT", url)
    xhr.setRequestHeader("Content-Type", "application/octet-stream")
    xhr.setRequestHeader("Accept", "application/json")
  } catch (cause) {
    throw toError(cause, "Could not prepare upload request")
  }
  signal.addEventListener("abort", abort, { once: true })
  try {
    await new Promise<void>((resolve, reject) => {
      xhr.upload.onprogress = (event) => {
        if (event.lengthComputable) onProgress(event.loaded)
      }
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) resolve()
        else reject(apiErrorFromResponse(xhr, xhr.responseText))
      }
      xhr.onerror = () =>
        reject(new UploadTransportError("Network error during upload"))
      xhr.ontimeout = () => reject(new UploadTransportError("Upload timed out"))
      xhr.onabort = () => reject(abortError())
      try {
        xhr.timeout = ticketTimeoutMs(expiresAtMs)
        xhr.send(body)
      } catch (cause) {
        reject(toError(cause, "Could not start upload"))
      }
    })
  } finally {
    signal.removeEventListener("abort", abort)
  }
}

async function withTransientRetry<T>(
  run: () => Promise<T>,
  signal: AbortSignal,
): Promise<T> {
  for (let attempt = 1; ; attempt += 1) {
    if (signal.aborted) throw abortError()
    let delayMs = UPLOAD_RETRY_BASE_DELAY_MS * 2 ** (attempt - 1)
    try {
      return await run()
    } catch (cause) {
      if (attempt >= UPLOAD_REQUEST_ATTEMPTS || !isTransientUploadError(cause))
        throw cause
      // A rate limit says how long to wait; never retry sooner than that.
      if (isApiError(cause) && cause.retryAfterSec !== null) {
        delayMs = Math.max(delayMs, cause.retryAfterSec * 1000)
      }
    }
    await waitBeforeRetry(delayMs, signal)
  }
}

function isTransientUploadError(cause: unknown): boolean {
  if (cause instanceof UploadTransportError) return true
  // `fetch` (the completion request) rejects with a TypeError offline.
  if (cause instanceof TypeError) return true
  if (!(cause instanceof ApiError)) return false
  // 501 and 507 are permanent: the server lacks the feature or the disk.
  // 410 (ticket expired) and 413 can never succeed on this ticket either.
  if (cause.status === 501 || cause.status === 507) return false
  return cause.status === 408 || cause.status === 429 || cause.status >= 500
}

function waitBeforeRetry(delayMs: number, signal: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) throw abortError()
    const onAbort = () => {
      clearTimeout(timer)
      reject(abortError())
    }
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort)
      resolve()
    }, delayMs)
    signal.addEventListener("abort", onAbort, { once: true })
  })
}

/** Until the ticket expires, plus a grace period. */
function ticketTimeoutMs(expiresAtMs: number): number {
  if (!Number.isFinite(expiresAtMs)) return 0
  return Math.max(
    MIN_UPLOAD_TIMEOUT_MS,
    expiresAtMs - Date.now() + UPLOAD_TIMEOUT_GRACE_MS,
  )
}

async function cancelUploadTicket(clipId: string): Promise<void> {
  try {
    await api.cancelClipUpload({ path: { clipId } })
  } catch {
    // Best effort: the caller fails or deletes the clip next, and the
    // server's expiry worker removes abandoned tickets anyway.
  }
}

function toError(cause: unknown, fallback: string): Error {
  return cause instanceof Error ? cause : new Error(fallback)
}
