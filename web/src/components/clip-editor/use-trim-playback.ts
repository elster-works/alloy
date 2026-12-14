import { createMemo, createSignal, type Accessor } from "solid-js"

import { useFrameLoop } from "@/components/video/video-player-hooks"
import type { VideoPlayerHandle } from "@/components/video/video-player-types"

export const MIN_TRIM_MS = 1000
/** Tolerance when deciding whether the trim still covers the full clip. */
const FULL_CLIP_TOLERANCE_MS = 50

export type TrimRange = { startMs: number; endMs: number }

type Timeline = { durationMs: number; trim: TrimRange }

export type TrimTarget = "start" | "end" | "move"

/** Persisted trim representation: a full-range selection is stored as null. */
export function toPersistedTrimRange(
  trim: TrimRange,
  trimmed: boolean,
): TrimRange | null {
  return trimmed
    ? { startMs: Math.round(trim.startMs), endMs: Math.round(trim.endMs) }
    : null
}

export function sameTrimRange(
  left: TrimRange | null,
  right: TrimRange | null,
): boolean {
  if (left === null || right === null) return left === right
  return left.startMs === right.startMs && left.endMs === right.endMs
}

function seedTimeline(durationMs: number, initial?: TrimRange): Timeline {
  if (!initial) return { durationMs, trim: { startMs: 0, endMs: durationMs } }
  return {
    durationMs,
    trim: {
      startMs: Math.min(
        Math.max(0, initial.startMs),
        Math.max(0, durationMs - MIN_TRIM_MS),
      ),
      endMs: Math.min(
        durationMs,
        Math.max(initial.endMs, initial.startMs + MIN_TRIM_MS),
      ),
    },
  }
}

/**
 * The single-range trim state machine shared by the upload editor and the
 * uploaded clip editor: one kept source range, the playhead in source time,
 * and playback that loops within the trimmed range.
 *
 * `initialDurationMs` and `initialTrim` seed the state once.
 * `canTrim` is read on every change. Everything returned is an
 * accessor or a handler. Pass `playerRef` to the player's `playerRef` prop.
 */
export function useTrimPlayback(options: {
  initialDurationMs: Accessor<number>
  initialTrim?: Accessor<TrimRange | undefined>
  canTrim?: Accessor<boolean>
}) {
  let player: VideoPlayerHandle | null = null
  const playerRef = (handle: VideoPlayerHandle | null) => {
    player = handle
  }
  const [playing, setPlaying] = createSignal(false)
  // Mount-time fact: whether the trim was seeded from persisted bounds. A
  // seeded end is a real cut point, so duration adoption must never treat it
  // as an "untouched full range" and expand it.
  let seededTrim = false
  // The latest playhead position, readable anywhere without tracking.
  let latestMs = 0
  // The trim is fitted into the duration, so the two change together. The
  // seed is taken once; later changes to the inputs don't reset an edit.
  const [timeline, setTimeline] = createSignal<Timeline>((previous) => {
    if (previous) return previous
    const initialTrim = options.initialTrim?.()
    seededTrim = initialTrim !== undefined
    const seeded = seedTimeline(options.initialDurationMs(), initialTrim)
    latestMs = seeded.trim.startMs
    return seeded
  })
  const durationMs = createMemo(() => timeline().durationMs)
  const trim = createMemo(() => timeline().trim, {
    equals: sameTrimRange,
  })
  const setTrim = (next: TrimRange) => {
    setTimeline((current) => ({ ...current, trim: next }))
  }

  // The playhead moves every animation frame while playing. `currentMs` is
  // the reactive read for what renders it; `getCurrentMs` is always the
  // latest value (a signal read lags until the next flush), and
  // `subscribeCurrentMs` lets a view place the playhead imperatively.
  const [currentMsValue, setCurrentMsSignal] = createSignal<number | null>(null)
  const currentMs = () => currentMsValue() ?? trim().startMs
  const currentMsListeners = new Set<() => void>()
  const getCurrentMs = () => latestMs
  const setCurrentMs = (next: number) => {
    latestMs = next
    setCurrentMsSignal(next)
    for (const listener of currentMsListeners) listener()
  }
  const subscribeCurrentMs = (listener: () => void) => {
    currentMsListeners.add(listener)
    return () => currentMsListeners.delete(listener)
  }

  // While playing, follow the player every animation frame and loop playback
  // back to the trim start when it runs past the trim end.
  useFrameLoop(playing, () => {
    if (!player) return
    const sourceMs = player.getCurrentTime() * 1000
    const { startMs, endMs } = trim()
    if (endMs > startMs && sourceMs >= endMs - 10) {
      player.seek(startMs / 1000)
      setCurrentMs(startMs)
    } else {
      setCurrentMs(sourceMs)
    }
  })

  const handleTimeUpdate = () => {
    // The player reports the real duration once metadata lands; adopt it and
    // re-fit the trim into the actual media bounds.
    const reported = Math.round((player?.getDuration() ?? 0) * 1000)
    if (reported <= 0 || reported === durationMs()) return
    setTimeline((current) => {
      if (current.durationMs === reported) return current
      const { startMs, endMs } = current.trim
      // Only an untouched end follows a longer duration. A persisted cut
      // that coincides with the duration hint must stay put.
      const full =
        !seededTrim && endMs >= current.durationMs - FULL_CLIP_TOLERANCE_MS
      return {
        durationMs: reported,
        trim: {
          startMs: Math.min(startMs, Math.max(0, reported - MIN_TRIM_MS)),
          endMs: endMs <= 0 || full ? reported : Math.min(endMs, reported),
        },
      }
    })
  }

  // A pause event can arrive after this seek. Never auto-resume a scrub.
  const seekPaused = (ms: number) => {
    setCurrentMs(ms)
    player?.seek(ms / 1000, false)
  }

  const seek = (ms: number) =>
    seekPaused(Math.min(Math.max(0, ms), durationMs() || ms))

  const scrub = (ms: number) => {
    player?.pause()
    seek(ms)
  }

  const togglePlayback = () => {
    if (!player) return
    if (playing()) {
      player.pause()
      return
    }
    // Restart from the trim start once the range has fully played, and pull
    // a playhead parked before the range into it.
    const { startMs, endMs } = trim()
    let target = getCurrentMs()
    if (target >= endMs - 10 || target < startMs) {
      target = startMs
      setCurrentMs(target)
    }
    if (Math.abs(player.getCurrentTime() * 1000 - target) > 80) {
      player.seek(target / 1000)
    }
    void player.play()
  }

  const stopPlayback = () => {
    if (!player) return
    player.pause()
    seekPaused(trim().startMs)
  }

  const handleEnded = () => {
    seek(trim().startMs)
    void player?.play()
  }

  // Keep the grabbed edge under the pointer. Moving the whole window
  // preserves its length and scrubs to the new cut-in frame.
  const adjustTrim = (target: TrimTarget, ms: number) => {
    if (options.canTrim && !options.canTrim()) return
    const { startMs, endMs } = trim()
    let cut: number
    if (target === "move") {
      const length = endMs - startMs
      if (length <= 0) return
      const maxStart = Math.max(0, durationMs() - length)
      cut = Math.round(Math.min(Math.max(0, ms), maxStart))
      setTrim({ startMs: cut, endMs: cut + length })
    } else {
      const start = target === "start"
      cut = Math.round(
        start
          ? Math.min(Math.max(0, ms), endMs - MIN_TRIM_MS)
          : Math.max(Math.min(durationMs(), ms), startMs + MIN_TRIM_MS),
      )
      // Merge with queued edits to the other edge in the same frame.
      setTimeline((current) => ({
        ...current,
        trim: { ...current.trim, [start ? "startMs" : "endMs"]: cut },
      }))
    }
    player?.pause()
    seekPaused(cut)
  }

  const resetTrim = () => {
    setTrim({ startMs: 0, endMs: durationMs() })
  }

  const rangeMs = createMemo(() => Math.max(0, trim().endMs - trim().startMs))
  const trimmed = createMemo(
    () =>
      durationMs() > 0 &&
      (trim().startMs > FULL_CLIP_TOLERANCE_MS ||
        trim().endMs < durationMs() - FULL_CLIP_TOLERANCE_MS),
  )

  return {
    /** Ref callback for the player's imperative handle. */
    playerRef,
    /** The player's handle, or null before it mounts. Not reactive. */
    player: () => player,
    playing,
    setPlaying,
    durationMs,
    trim,
    setTrim,
    currentMs,
    subscribeCurrentMs,
    getCurrentMs,
    setCurrentMs,
    rangeMs,
    trimmed,
    handleTimeUpdate,
    seek,
    togglePlayback,
    stopPlayback,
    handleEnded,
    adjustTrim,
    scrub,
    resetTrim,
  }
}

export type TrimPlayback = ReturnType<typeof useTrimPlayback>
