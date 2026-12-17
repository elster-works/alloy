import { createSignal, onSettled, type Accessor } from "solid-js"

import {
  exitFullscreenBestEffort,
  isFullscreenElement,
  requestFullscreenBestEffort,
} from "@/lib/fullscreen"
import {
  applyPlayerVolume,
  flushPlayerVolume,
  readPlayerVolume,
  writePlayerVolume,
} from "@/lib/player-volume"
import { useEventListener } from "@/ui/hooks/use-event-listener"

import type { VideoKeyCommand } from "./video-player-shell"
import type { PlayerStore } from "./video-player-store"
import type { VideoPlayerProps } from "./video-player-types"

interface VideoPlayerControlsOptions {
  store: PlayerStore
  container: () => HTMLDivElement | undefined
  getCurrentTime: () => number
  getDuration: () => number
  isCoarsePointer: Accessor<boolean>
  pauseInternal: () => void
  playerRef: () => VideoPlayerProps["playerRef"]
  playInternal: (reportBlocked?: boolean) => Promise<void>
  seekInternal: (targetSec: number, keepPlaying?: boolean) => void
  setChromeVisible: (visible: boolean) => void
  video: () => HTMLVideoElement | undefined
  /** Playback was asked for and not taken back, whatever the element does. */
  wantsPlay: () => boolean
  /** This player entered or left fullscreen. */
  onFullscreenChange?: (fullscreen: boolean) => void
}

export function useVideoPlayerControls(options: VideoPlayerControlsOptions) {
  const { store, video, playInternal, pauseInternal, seekInternal } = options

  // Volume lives in the shared player-volume store. The element is written
  // here too, inside the gesture, so unmuting counts as user activation for
  // the play() that may follow.
  const setMuted = (next: boolean) => {
    const element = video()
    if (element) element.muted = next
    writePlayerVolume({ volume: readPlayerVolume().volume, muted: next })
  }

  const setVolume = (next: number) => {
    const volume = Math.max(0, Math.min(1, next))
    const value = {
      volume,
      muted: volume > 0 ? false : readPlayerVolume().muted,
    }
    const element = video()
    if (element) applyPlayerVolume(element, value)
    writePlayerVolume(value)
  }

  const setPlaybackRate = (playbackRate: number) => {
    store.set({ playbackRate })
    const element = video()
    if (element) element.playbackRate = playbackRate
  }

  // The handle reads everything at call time, so it is handed out once.
  onSettled(() => {
    const playerRef = options.playerRef()
    if (!playerRef) return
    playerRef({
      play: () => playInternal(),
      pause: pauseInternal,
      seek: seekInternal,
      getCurrentTime: options.getCurrentTime,
      getDuration: options.getDuration,
      setVolume,
      setMuted,
    })
    return () => playerRef(null)
  })

  const togglePlay = () => {
    const element = video()
    if (!element) return
    // An element loading another source is paused whatever was asked of
    // it, and the button still shows Pause. The toggle then takes the
    // request back instead of making it again.
    const waitingToPlay =
      options.wantsPlay() && element.paused && !element.ended
    if (!waitingToPlay && (element.paused || element.ended)) {
      void playInternal()
      return
    }
    pauseInternal()
  }

  const toggleMute = () => setMuted(!readPlayerVolume().muted)

  const volumeBy = (delta: number) => {
    setVolume(readPlayerVolume().volume + delta)
  }

  const seekBy = (deltaSec: number) =>
    seekInternal(options.getCurrentTime() + deltaSec)

  const toggleFullscreen = () => {
    const element = options.container()
    if (!element) return
    if (isFullscreenElement(element)) {
      exitFullscreenBestEffort("video player")
      return
    }
    requestFullscreenBestEffort(element, "video player")
  }

  // Entering or leaving fullscreen re-reveals the chrome, and on touch
  // devices releases the orientation lock so the clip can rotate. Other
  // elements' fullscreen changes fire here too, hence the remembered state.
  const [fullscreenContainer, setFullscreenContainer] =
    createSignal<HTMLDivElement | null>(null)
  let wasFullscreen = false
  useEventListener(document, "fullscreenchange", () => {
    const element = options.container()
    const fullscreen = isFullscreenElement(element)
    if (fullscreen === wasFullscreen) return
    wasFullscreen = fullscreen
    setFullscreenContainer(fullscreen && element ? element : null)
    if (fullscreen && options.isCoarsePointer()) unlockOrientation()
    options.setChromeVisible(true)
    options.onFullscreenChange?.(fullscreen)
  })

  const keyCommand: VideoKeyCommand = {
    togglePlay,
    toggleMute,
    seekBy,
    seekTo: (seconds) =>
      seekInternal(Number.isFinite(seconds) ? seconds : store.get().duration),
    seekPercent: (percent) =>
      seekInternal(store.get().duration * Math.min(1, Math.max(0, percent))),
    volumeBy,
    toggleFullscreen,
  }

  return {
    keyCommand,
    setPlaybackRate,
    setVolume,
    finishVolumeChange: flushPlayerVolume,
    fullscreenContainer,
    toggleFullscreen,
    toggleMute,
    togglePlay,
  }
}

// `ScreenOrientation.unlock` is missing from some engines (and from older
// DOM typings), so probe for it.
function unlockOrientation(): void {
  const orientation: (ScreenOrientation & { unlock?: () => void }) | undefined =
    screen.orientation
  orientation?.unlock?.()
}
