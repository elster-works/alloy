import type { BatchClipFailure } from "@/api/schema.gen"

/** The most clips one batch request accepts (api/openapi.yaml). */
const CLIP_BATCH_LIMIT = 100
/** How many clips are read at once while checking an unclear batch. */
const CHECK_CONCURRENCY = 6

/** What became of each clip. Every id is in exactly one list. */
interface ClipBatchTally {
  /** The clip has the change. */
  done: string[]
  /** The clip does not have the change. */
  failed: string[]
  /** Neither the request nor the check afterwards could tell. */
  unknown: string[]
}

export interface ClipBatchOutcome extends ClipBatchTally {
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
  /** Reads whether a clip has the change. Rejects when it can't tell. */
  check: (clipId: string) => Promise<boolean>
  /** Shows finished clips, after each batch and before the next is sent. */
  onDone: (clipIds: string[]) => void
}

/**
 * Applies a bulk change in batches. A request that fails without a clear
 * refusal may still have changed clips, so each clip of that batch is read
 * back. The first failed request ends the run, and the clips it never sent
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
    let unclear: string[] = []
    try {
      const result = await options.send(batch)
      done.push(...result.done)
      for (const { clipId, code } of result.failed) {
        // The change may have landed before an internal error, and a missing
        // clip is what a delete asked for.
        if (code === "internal" || code === "not_found") unclear.push(clipId)
        else outcome.failed.push(clipId)
      }
    } catch (cause) {
      outcome.error = cause
      if (options.isRefusal(cause)) outcome.failed.push(...batch)
      else unclear = batch
    }

    const checked = await checkClips(unclear, options.check)
    done.push(...checked.done)
    outcome.failed.push(...checked.failed)
    outcome.unknown.push(...checked.unknown)
    if (done.length > 0) options.onDone(done)
    outcome.done.push(...done)
  }
  outcome.failed.push(...clipIds.slice(sent))
  return outcome
}

async function checkClips(
  clipIds: readonly string[],
  check: ClipBatchOptions["check"],
): Promise<ClipBatchTally> {
  const checked: ClipBatchTally = { done: [], failed: [], unknown: [] }
  const queue = clipIds.values()
  const worker = async () => {
    for (const clipId of queue) {
      try {
        const changed = await check(clipId)
        checked[changed ? "done" : "failed"].push(clipId)
      } catch {
        checked.unknown.push(clipId)
      }
    }
  }
  await Promise.all(Array.from({ length: CHECK_CONCURRENCY }, worker))
  return checked
}
