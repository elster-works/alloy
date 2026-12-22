import { createMemo, createSignal, type Accessor } from "solid-js"

import {
  MIN_TRIM_MS,
  sameTrimRange,
  toPersistedTrimRange,
  type TrimRange,
  useTrimPlayback,
} from "@/components/clip-editor/use-trim-playback"
import { t } from "@/i18n"
import { type ClipRow, trimClip } from "@/lib/clip-queries"
import { errorMessage } from "@/lib/error-message"

/**
 * Playback, the unsaved trim and its save, for one version of a clip's
 * media. The editor makes a new one when the media changes.
 */
export function useClipTrim(options: {
  row: Accessor<ClipRow>
  /** No committed media to trim yet. */
  mediaPending: Accessor<boolean>
  canTrim: Accessor<boolean>
}) {
  // Persisted trim bounds are in the ready server source's timeline.
  const initialTrim = createMemo<TrimRange | undefined>(() => {
    const { trimStartMs: startMs, trimEndMs: endMs } = options.row()
    return !options.mediaPending() && startMs !== null && endMs !== null
      ? { startMs, endMs }
      : undefined
  })
  const playback = useTrimPlayback({
    // The editor timeline is the uncut source's. durationMs (the cut's
    // length) understates it, so when the source duration is missing the
    // seeded trim must still fit — clamping bounds into the cut's shorter
    // timeline would corrupt them.
    initialDurationMs: () =>
      Math.max(
        options.row().sourceDurationMs ?? options.row().durationMs ?? 0,
        initialTrim()?.endMs ?? 0,
      ),
    initialTrim,
    canTrim: options.canTrim,
  })
  const [pending, setPending] = createSignal(false)
  // The range a failed save was for. Moving a handle makes it out of date.
  const [failure, setFailure] = createSignal<{
    trim: TrimRange
    cause: unknown
  } | null>(null)
  const changed = () =>
    options.canTrim() &&
    !sameTrimRange(
      toPersistedTrimRange(playback.trim(), playback.trimmed()),
      initialTrim() ?? null,
    )
  const canSave = () =>
    changed() && playback.rangeMs() >= MIN_TRIM_MS && !pending()

  // Resolves true only when the trim was persisted, so callers that leave a
  // trim UI on save (the mobile trim view) can stay put on failure.
  const save = async (): Promise<boolean> => {
    if (!canSave()) return false
    playback.player()?.pause()
    const trim = playback.trim()
    setPending(true)
    setFailure(null)
    try {
      await trimClip(options.row().id, {
        startMs: Math.round(trim.startMs),
        endMs: Math.round(trim.endMs),
      })
      playback.setTrim({ startMs: 0, endMs: 0 })
      playback.setCurrentMs(0)
      return true
    } catch (cause) {
      setFailure({ trim, cause })
      return false
    } finally {
      setPending(false)
    }
  }

  return {
    playback,
    initialTrim,
    changed,
    canSave,
    pending,
    error: () => {
      const last = failure()
      return last && sameTrimRange(last.trim, playback.trim())
        ? errorMessage(last.cause, t("Couldn't trim the clip"))
        : null
    },
    save,
  }
}
