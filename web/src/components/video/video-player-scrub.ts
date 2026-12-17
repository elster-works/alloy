/** A timeline drag, as the scrubber reports it. */
export interface ScrubHandlers {
  /** The pointer went down at `seconds`. Shows it without seeking. */
  start: (seconds: number) => void
  /** The pointer moved to `seconds`. */
  move: (seconds: number) => void
  /** The pointer was released (or cancelled) at `seconds`. */
  end: (seconds: number) => void
}

/**
 * Drag seeking that keeps one seek in flight. Every seek on a network source
 * restarts a range request, and one per pointer move leaves the decoder no
 * time to put a frame on screen. So the drag pauses playback, seeks to the
 * newest target whenever the previous seek lands (`fastSeek`, to the nearest
 * keyframe, where the browser has it), and finishes with one exact seek to
 * where the pointer let go, resuming playback if it was playing before.
 */
export function createScrubSeek(options: {
  video: () => HTMLVideoElement | undefined
  /** Clamps a timeline position to the media's range. */
  clamp: (seconds: number) => number
  /** Moves the shown playhead without touching the element. */
  show: (seconds: number) => void
  pause: () => void
  /** The player's exact seek. */
  seek: (seconds: number, keepPlaying: boolean) => void
}): ScrubHandlers & {
  active: () => boolean
  /** Drops a drag without seeking, for media that changed under it. */
  cancel: () => void
} {
  let session: {
    element: HTMLVideoElement
    resume: boolean
    /** The newest target, waiting for the seek in flight to land. */
    queued: number | null
  } | null = null

  const seekTo = (element: HTMLVideoElement, seconds: number) => {
    // `fastSeek` is missing from Chromium, whatever the DOM typings say.
    if ("fastSeek" in element && typeof element.fastSeek === "function") {
      element.fastSeek(seconds)
    } else {
      element.currentTime = seconds
    }
  }

  // A seek can land before its `seeked` event is dispatched, and a move in
  // between starts the next seek directly. The event then finds a seek in
  // flight and leaves the queue to that seek's own event.
  const onSeeked = () => {
    if (!session || session.queued === null || session.element.seeking) return
    const target = session.queued
    session.queued = null
    seekTo(session.element, target)
  }

  const stop = () => {
    session?.element.removeEventListener("seeked", onSeeked)
    session = null
  }

  return {
    active: () => session !== null,
    cancel: stop,
    start: (seconds) => {
      stop()
      const element = options.video()
      if (!element) return
      session = {
        element,
        resume: !element.paused && !element.ended,
        queued: null,
      }
      element.addEventListener("seeked", onSeeked)
      if (session.resume) options.pause()
      options.show(options.clamp(seconds))
    },
    move: (seconds) => {
      if (!session) return
      const target = options.clamp(seconds)
      options.show(target)
      if (session.element.seeking) {
        session.queued = target
      } else {
        // This target is newer than anything still queued.
        session.queued = null
        seekTo(session.element, target)
      }
    },
    end: (seconds) => {
      if (!session) return
      const { resume } = session
      stop()
      // Setting `currentTime` replaces a seek still in flight.
      options.seek(seconds, resume)
    },
  }
}
