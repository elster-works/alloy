function finiteDuration(seconds: number): number {
  return Number.isFinite(seconds) && seconds > 0 ? seconds : 0
}

export function readPlaybackClock(
  video: HTMLVideoElement,
  durationHint: number | undefined,
) {
  const duration =
    finiteDuration(durationHint ?? 0) || finiteDuration(video.duration)
  const clamp = (time: number) => Math.max(0, Math.min(duration, time))
  return { duration, currentTime: clamp(video.currentTime || 0), clamp }
}

export type PlaybackClock = ReturnType<typeof readPlaybackClock>
