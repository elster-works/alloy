import { createEffect, onSettled } from "solid-js"

import { applyPlayerVolume } from "@/lib/player-volume"

import type { PlayerStore } from "./video-player-store"
import { readPlaybackClock } from "./video-player-timeline"
import type { VideoPlayerProps } from "./video-player-types"

type SourceState = { identity: string; mediaKey: string }

/** Mutable flags the player's handlers share. */
export type PlaybackFlags = {
  /** Bumped to drop the result of an outdated `play()` request. */
  playRequestId: number
  ended: boolean
  /**
   * Whether the media should be playing: asked for by the viewer or by
   * autoplay, and not paused, ended or refused since. Media that is still
   * loading starts, or stays paused, by this.
   */
  wantsPlay: boolean
}

/**
 * Keep source changes and the element's playback events on the same timeline.
 * A new identity starts over. A quality switch for the same clip
 * resumes from the previous position after metadata loads.
 */
export function usePlaybackEvents(
  props: VideoPlayerProps,
  options: {
    store: PlayerStore
    video: () => HTMLVideoElement | undefined
    identity: () => string
    /** Null while the source is not decided yet. */
    mediaKey: () => string | null
    isCoarsePointer: () => boolean
    flags: PlaybackFlags
    setPlayingState: (playing: boolean) => void
    clearBuffering: () => void
    clearChromeHideTimer: () => void
    syncBuffered: () => void
    playInternal: (reportBlocked?: boolean) => Promise<void>
    syncTime: () => void
    /** A new source is loading: whatever acted on the old one is void. */
    onSourceChange: () => void
  },
) {
  const { store, flags } = options
  /** Where a reload of the same media picks up again. */
  let resume: number | null = null
  let prevSource: SourceState | null = null
  // Set from a reload until its metadata arrives, which is where a start
  // (the position and autoplay) is applied.
  let awaitingMetadata = false

  const markFrameRendered = () => {
    if (store.get().hasRenderedFrame) return
    store.set({ hasRenderedFrame: true })
    props.onFrameReady?.()
  }

  const handleLoadedMetadata = () => {
    const element = options.video()
    if (!element) return
    awaitingMetadata = false
    const clock = readPlaybackClock(element, props.durationHint)
    const nextDuration = clock.duration
    applyPlayerVolume(element)
    element.playbackRate = store.get().playbackRate
    store.set({
      duration: nextDuration,
      bufferedStart: 0,
      bufferedEnd: 0,
      status: { kind: "ready" },
    })
    options.clearBuffering()

    const pending = resume
    resume = null
    const target =
      pending !== null
        ? nextDuration > 0
          ? Math.min(pending, nextDuration)
          : pending
        : clock.clamp(props.initialTime ?? 0)
    const mediaTarget = clock.clamp(target)
    if (pending !== null) {
      try {
        element.currentTime = mediaTarget
      } catch {
        // Seeking can throw before the element has a seekable range.
      }
    } else if (element.currentTime !== mediaTarget) {
      element.currentTime = mediaTarget
    }
    store.set({ currentTime: target })
    // A native autoplay attribute would also start paused quality switches,
    // and media the viewer paused while it was loading.
    if (flags.wantsPlay) void options.playInternal(false)
    options.syncBuffered()
  }

  const resetForSource = (isNewMedia: boolean, isElementReload: boolean) => {
    options.onSourceChange()
    if (isElementReload) {
      flags.playRequestId += 1
      store.set({
        status: { kind: "loading" },
        bufferedStart: 0,
        bufferedEnd: 0,
        hasRenderedFrame: false,
      })
    }
    options.clearBuffering()
    options.clearChromeHideTimer()
    store.set({
      chromeVisible: !(options.isCoarsePointer() && props.autoPlay),
    })

    if (isNewMedia) {
      resume = null
      store.set({ duration: 0, currentTime: 0, posterHeld: true })
      options.setPlayingState(false)
      flags.ended = false
      flags.wantsPlay = Boolean(props.autoPlay)
    } else if (!awaitingMetadata) {
      resume = store.get().currentTime
    }
    // A switch that lands before the media loaded keeps the position that
    // was pending: an earlier switch's, or the start. A clip opened from
    // its list row switches like that when the full detail names a
    // rendition the row did not have yet. Whether it then plays is
    // `wantsPlay` in every case, which a reload leaves alone.

    if (!isElementReload) return
    awaitingMetadata = true
    const element = options.video()
    if (!element) return
    if (element.readyState >= HTMLMediaElement.HAVE_METADATA)
      handleLoadedMetadata()
    if (element.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA)
      markFrameRendered()
  }

  // Runs after the element took the new `src`.
  // The reset itself runs in a microtask: it is handler work (it reads the
  // current props and calls back into the player), and a microtask still
  // lands before the element fires any media event for the new source.
  let disposed = false
  onSettled(() => () => {
    disposed = true
  })
  createEffect(
    () => ({ identity: options.identity(), mediaKey: options.mediaKey() }),
    (next) => {
      // An undecided source has nothing to reset to. The first decided one
      // then starts the media as new, autoplay included.
      if (next.mediaKey === null) return
      const previous = prevSource
      const isNewMedia = !previous || previous.identity !== next.identity
      const isElementReload = !previous || previous.mediaKey !== next.mediaKey
      if (!isNewMedia && !isElementReload) return
      prevSource = { identity: next.identity, mediaKey: next.mediaKey }
      queueMicrotask(() => {
        if (!disposed) resetForSource(isNewMedia, isElementReload)
      })
    },
  )

  const handleTimeUpdate = () => {
    options.syncTime()
    options.syncBuffered()
  }

  const handleEnded = () => {
    options.setPlayingState(false)
    options.syncTime()
    if (flags.ended) return
    flags.ended = true
    props.onEnded?.()
  }

  return {
    handleLoadedMetadata,
    markFrameRendered,
    handleTimeUpdate,
    handleEnded,
  }
}
