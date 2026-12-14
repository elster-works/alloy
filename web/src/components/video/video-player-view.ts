import type { PlaybackClock } from "./video-player-timeline"

type PlayedRange = { start: number; end: number }

// Keep watched portions on the clip's timeline across quality switches.
// The browser's played ranges exclude seeks, pauses, and buffering; merging
// them also prevents replaying the same portion from qualifying by itself.
export function createPlayThresholdTracker() {
  let identity: string | undefined
  let watched: PlayedRange[] = []
  let fired = false

  return (
    source: string,
    played: TimeRanges,
    clock: PlaybackClock,
  ): boolean => {
    if (identity !== source) {
      identity = source
      watched = []
      fired = false
    }
    if (fired) return false

    const { duration, clamp } = clock
    if (!Number.isFinite(duration) || duration <= 0) return false

    const ranges = [...watched]
    for (let i = 0; i < played.length; i++) {
      const start = clamp(played.start(i))
      const end = clamp(played.end(i))
      if (end > start) ranges.push({ start, end })
    }
    ranges.sort((a, b) => a.start - b.start)
    watched = []
    for (const range of ranges) {
      const previous = watched[watched.length - 1]
      if (previous && range.start <= previous.end) {
        previous.end = Math.max(previous.end, range.end)
      } else {
        watched.push(range)
      }
    }

    const watchedSeconds = watched.reduce(
      (total, range) => total + range.end - range.start,
      0,
    )
    fired = watchedSeconds >= duration * 0.2
    return fired
  }
}
