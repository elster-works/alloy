import type { BatchClipFailure } from "@/api/schema.gen"

/** The most clips one batch request accepts (api/openapi.yaml). */
const CLIP_BATCH_LIMIT = 100

/** What became of each clip. Every id is in exactly one list. */
export interface ClipBatchOutcome {
  /** The clip has the change. */
  done: string[]
  /** The clip does not have the change. */
  failed: string[]
  /** The request failed ambiguously; the clip may or may not have changed. */
  unknown: string[]
  /** What ended the run before every clip was sent. */
  error: unknown
}

interface ClipBatchOptions {
  clipIds: readonly string[]
  /** Sends one batch. */
  send: (
    clipIds: string[],
  ) => Promise<{ done: string[]; failed: BatchClipFailure[] }>
  /** True when the error means the server changed none of the batch. */
  isRefusal: (cause: unknown) => boolean
  /** True when a `not_found` item already satisfies the action (delete). */
  notFoundIsDone?: boolean
  /** Shows finished clips, after each batch and before the next is sent. */
  onDone: (clipIds: string[]) => void
}

/**
 * Applies a bulk change in batches. A 4xx refusal marks the batch failed; a
 * lost response or 5xx marks it unknown because the server may still have
 * applied part of it. The first failed request ends the run, and unsent clips
 * count as failed.
 */
export async function runClipBatches(
  options: ClipBatchOptions,
): Promise<ClipBatchOutcome> {
  const { clipIds } = options
  const outcome: ClipBatchOutcome = {
    done: [],
    failed: [],
    unknown: [],
    error: null,
  }
  let sent = 0
  while (sent < clipIds.length && outcome.error === null) {
    const batch = clipIds.slice(sent, sent + CLIP_BATCH_LIMIT)
    sent += batch.length
    const done: string[] = []
    try {
      const result = await options.send(batch)
      done.push(...result.done)
      for (const { clipId, code } of result.failed) {
        if (code === "not_found" && options.notFoundIsDone) done.push(clipId)
        else if (code === "internal") outcome.unknown.push(clipId)
        else outcome.failed.push(clipId)
      }
    } catch (cause) {
      outcome.error = cause
      if (options.isRefusal(cause)) outcome.failed.push(...batch)
      else outcome.unknown.push(...batch)
    }

    if (done.length > 0) options.onDone(done)
    outcome.done.push(...done)
  }
  outcome.failed.push(...clipIds.slice(sent))
  return outcome
}
