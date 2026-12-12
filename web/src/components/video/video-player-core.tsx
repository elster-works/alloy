import { createEffect, createMemo, createSignal, merge, Show } from "solid-js"

import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { readPlayerVolume, usePlayerVolume } from "@/lib/player-volume"
import { useMediaQuery } from "@/ui/hooks/use-media-query"

import { useMediaEngine } from "./video-media-engine"
import { useActiveVideoPlayer } from "./video-player-active"
import { useVideoPlayerControls } from "./video-player-controls"
import {
  type PlaybackFlags,
  usePlaybackEnd,
  useRenderedFrame,
  useSourceLoading,
} from "./video-player-core-events"
import {
  useControlledVideoClick,
  useVideoChromePointerHandlers,
} from "./video-player-core-interactions"
import type { PlayerCoreProps } from "./video-player-core-types"
import {
  chromeHideDelay,
  useFrameLoop,
  useFullscreenContainer,
  usePlayThreshold,
  useVideoChromeVisibility,
} from "./video-player-hooks"
import {
  BareShell,
  ChromeBar,
  ChromeShell,
  LoadOverlay,
} from "./video-player-shell"
import { createPlayerStore, PlayerStoreProvider } from "./video-player-store"
import { readPlaybackClock } from "./video-player-timeline"
import type { VideoMouseEvent } from "./video-player-types"
import { VideoFrame } from "./video-player-video"
import { isInterruptedPlayRequest, mediaErrorMessage } from "./video-source"

export function PlayerCore(input: PlayerCoreProps) {
  const props = merge(
    { chromeSize: "default" as const, enableHorizontalSeekShortcuts: true },
    input,
  )
  // Plain variables, not signals: the elements exist before anything reads
  // them, and switching shells replaces both through their refs.
  let video: HTMLVideoElement | undefined
  let container: HTMLDivElement | undefined
  // The container as a signal too, for the settings menu, which renders
  // into it and so must see it once it exists.
  const [containerElement, setContainerElement] = createSignal<
    HTMLDivElement | undefined
  >(undefined, { ownedWrite: true })
  const getVideo = () => video
  const getContainer = () => container
  const store = createPlayerStore()
  const state = store.state
  const engine = useMediaEngine(
    () => props.spec,
    getVideo,
    () => props.renditionPlayback,
    () => props.playbackRange,
  )
  const fullscreenContainer = useFullscreenContainer(getContainer)
  const isFullscreen = () => fullscreenContainer() !== null
  const volumeState = usePlayerVolume()
  const flags: PlaybackFlags = { playRequestId: 0, rangeEnded: false }
  let bufferingTimer: number | null = null

  const markFrameRendered = useRenderedFrame(store, () => props.onFrameReady)
  const isCoarsePointer = useMediaQuery("(pointer: coarse)")

  const {
    setChromeVisible,
    scheduleChromeHide,
    clearChromeHideTimer,
    setChromePinned,
  } = useVideoChromeVisibility(store, getContainer, isCoarsePointer)

  const readClock = (element: HTMLVideoElement) =>
    readPlaybackClock(element, props.playbackRange, props.durationHint)
  const readDuration = () => (video ? readClock(video).duration : 0)
  const readCurrentTime = () => (video ? readClock(video).currentTime : 0)

  const checkPlayThreshold = usePlayThreshold({
    identity: () => props.identity,
    playbackRange: () => props.playbackRange,
    durationHint: () => props.durationHint,
    onPlayThreshold: () => props.onPlayThreshold,
  })

  const syncTime = () => {
    if (!video) return
    const nextTime = readCurrentTime()
    store.set({ currentTime: nextTime, duration: readDuration() })
    props.onTimeUpdate?.(nextTime)
    checkPlayThreshold(video)
  }

  const syncBuffered = () => {
    if (!video || video.buffered.length === 0) {
      store.set({ bufferedEnd: 0 })
      return
    }
    store.set({
      bufferedEnd: readClock(video).toPlaybackTime(
        video.buffered.end(video.buffered.length - 1),
      ),
    })
  }

  const clearBuffering = () => {
    if (bufferingTimer !== null) {
      window.clearTimeout(bufferingTimer)
      bufferingTimer = null
    }
    store.set({ buffering: false })
  }

  // `waiting`/`stalled` fire spuriously while paused and on keyframe-aligned
  // seeks; only a stall during intended playback should surface the spinner,
  // and only after a short debounce so brief buffer refills don't flicker it.
  const handleWaiting = () => {
    if (!video || video.paused) return
    if (bufferingTimer !== null) return
    bufferingTimer = window.setTimeout(() => {
      bufferingTimer = null
      store.set({ buffering: true })
    }, 200)
  }

  const setPlayingState = (next: boolean) => {
    if (store.get().playing === next) return
    store.set(next ? { playing: true, posterHeld: false } : { playing: false })
    props.onPlayingChange?.(next)
  }

  const showPlaybackError = (message: string) => {
    if (props.onPlaybackError) {
      store.set({ status: { kind: "ready" } })
      props.onPlaybackError(message)
    } else {
      store.set({ status: { kind: "error", message } })
    }
  }

  const reportError = () => {
    // The engine may recover by stepping down one playable quality tier;
    // the media key change resets load state.
    syncTime()
    if (engine.onMediaError()) return
    const message = mediaErrorMessage(video ?? null)
    clearBuffering()
    setPlayingState(false)
    showPlaybackError(message)
  }

  const playInternal = async (reportBlocked = true) => {
    const element = video
    if (!element) return
    const clock = readClock(element)
    if (clock.duration > 0 && clock.currentTime >= clock.duration - 0.01) {
      element.currentTime = clock.toMediaTime(0)
      store.set({ currentTime: 0 })
    }
    flags.rangeEnded = false
    const requestId = flags.playRequestId + 1
    flags.playRequestId = requestId
    try {
      await element.play()
    } catch (err) {
      if (requestId !== flags.playRequestId || isInterruptedPlayRequest(err)) {
        return
      }
      if (!reportBlocked) return
      showPlaybackError(errorMessage(err, t("Playback failed")))
    }
  }

  const pauseInternal = () => {
    flags.playRequestId += 1
    video?.pause()
  }

  const seekInternal = (
    targetSec: number,
    keepPlaying: boolean = store.get().playing,
  ) => {
    if (!video) return
    const clock = readClock(video)
    const dur = clock.duration
    const bounds = props.shortcutBounds
    const min = Math.max(0, bounds?.start ?? 0)
    const max = Math.max(
      min,
      Math.min(dur > 0 ? dur : targetSec, bounds?.end ?? dur),
    )
    const clamped = Math.max(
      min,
      Math.min(max, Number.isFinite(targetSec) ? targetSec : 0),
    )
    video.currentTime = clock.toMediaTime(clamped)
    flags.rangeEnded = dur > 0 && clamped >= dur - 0.01
    store.set({ posterHeld: false, currentTime: clamped })
    props.onTimeUpdate?.(clamped)
    if (keepPlaying) void playInternal()
  }

  // Volume changes from other players or tabs land through the shared store.
  // `muted` and `volume` are element properties; the markup can't set them.
  createEffect(volumeState, ({ volume, muted }) => {
    if (!video) return
    video.volume = volume
    video.muted = muted
  })

  useFrameLoop(() => state.playing, syncTime)

  const {
    keyCommand,
    setPlaybackRate,
    setVolume,
    finishVolumeChange,
    toggleFullscreen,
    toggleMute,
    togglePlay,
  } = useVideoPlayerControls({
    store,
    container: getContainer,
    getCurrentTime: readCurrentTime,
    getDuration: readDuration,
    isCoarsePointer,
    pauseInternal,
    playerRef: () => props.playerRef,
    playInternal,
    seekInternal,
    setChromeVisible,
    shortcutBounds: () => props.shortcutBounds,
    video: getVideo,
  })

  const { activatePlayer, focusPlayerContainer } = useActiveVideoPlayer({
    autoPlay: () => props.autoPlay,
    controls: () => props.controls,
    container: getContainer,
    enableHorizontalSeekShortcuts: () => props.enableHorizontalSeekShortcuts,
    keyCommand,
  })

  createEffect(
    () => ({
      autoPlay: props.autoPlay,
      coarse: isCoarsePointer(),
      playing: state.playing,
    }),
    ({ autoPlay, coarse, playing }) => {
      if (coarse && autoPlay) {
        clearChromeHideTimer()
        setChromeVisible(false)
        return
      }
      if (playing) {
        scheduleChromeHide(chromeHideDelay(coarse))
      } else {
        clearChromeHideTimer()
        if (!coarse) setChromeVisible(true)
      }
    },
  )

  const handleLoadedMetadata = useSourceLoading({
    store,
    video: getVideo,
    identity: () => props.identity,
    mediaKey: engine.mediaKey,
    playbackRange: () => props.playbackRange,
    durationHint: () => props.durationHint,
    initialTime: () => props.initialTime,
    autoPlay: () => props.autoPlay,
    isCoarsePointer,
    flags,
    setPlayingState,
    clearBuffering,
    clearChromeHideTimer,
    syncBuffered,
    playInternal,
    markFrameRendered,
  })
  const { handleTimeUpdate, handleEnded } = usePlaybackEnd({
    video: getVideo,
    playbackRange: () => props.playbackRange,
    durationHint: () => props.durationHint,
    loop: () => props.loop,
    flags,
    setPlayingState,
    syncTime,
    syncBuffered,
    playInternal,
    onEnded: () => props.onEnded,
  })
  const {
    handlePointerMove: handleChromePointerMove,
    handlePointerLeave: handleChromePointerLeave,
  } = useVideoChromePointerHandlers({
    store,
    clearChromeHideTimer,
    isCoarsePointer,
    scheduleChromeHide,
    setChromeVisible,
  })

  const handleControlledVideoClick = useControlledVideoClick({
    store,
    clearChromeHideTimer,
    isCoarsePointer,
    onVideoClick: () => props.onVideoClick,
    scheduleChromeHide,
    setChromeVisible,
    togglePlay,
  })

  const loadingLabel = () =>
    engine.switchingRendition() ? t("Loading quality...") : undefined
  const overlayBuffering = () => state.buffering || engine.switchingRendition()

  const setVideo = (element: HTMLVideoElement) => {
    video = element
    // The element starts at the shared volume; the effect above follows
    // later changes.
    const { volume, muted } = readPlayerVolume()
    element.volume = volume
    element.muted = muted
  }
  const setContainer = (element: HTMLDivElement) => {
    container = element
    setContainerElement(element)
  }

  const renderVideo = (onClick?: (event: VideoMouseEvent) => void) => (
    <VideoFrame
      videoRef={setVideo}
      anonymousMedia={props.anonymousMedia}
      mediaUrl={engine.src()}
      poster={props.poster}
      posterBlurHash={props.posterBlurHash}
      fallbackSeed={props.fallbackSeed ?? props.identity}
      aspectRatio={props.aspectRatio}
      placeholderVisible={!state.hasRenderedFrame}
      posterVisible={
        Boolean(props.poster) && (state.posterHeld || !state.hasRenderedFrame)
      }
      autoPlay={props.autoPlay}
      loop={props.loop && !props.playbackRange}
      onPointerDown={focusPlayerContainer}
      onClick={onClick}
      onLoadedMetadata={handleLoadedMetadata}
      onLoadedData={markFrameRendered}
      onCanPlay={() => {
        markFrameRendered()
        clearBuffering()
      }}
      onWaiting={handleWaiting}
      onStalled={handleWaiting}
      onPlaying={(event) => {
        clearBuffering()
        if (
          event.currentTarget.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA
        )
          markFrameRendered()
      }}
      onDurationChange={syncTime}
      onTimeUpdate={handleTimeUpdate}
      onProgress={syncBuffered}
      onPlay={() => setPlayingState(true)}
      onPause={() => {
        setPlayingState(false)
        clearBuffering()
        syncTime()
      }}
      onEnded={handleEnded}
      onError={reportError}
      onDetachWhilePlaying={() => {
        setPlayingState(false)
        clearBuffering()
      }}
    />
  )

  const controlled = createMemo(() => props.controls)

  return (
    <Show
      when={controlled()}
      fallback={
        <BareShell
          containerRef={setContainer}
          class={props.class}
          status={state.status}
          buffering={overlayBuffering()}
          loadingLabel={loadingLabel()}
          aspectRatio={props.aspectRatio}
          maxDisplayHeight={props.maxDisplayHeight}
          onPointerDown={activatePlayer}
          onFocus={activatePlayer}
        >
          {renderVideo((event) => props.onVideoClick?.(event))}
        </BareShell>
      }
    >
      <PlayerStoreProvider value={store}>
        <ChromeShell
          containerRef={setContainer}
          class={props.class}
          aspectRatio={props.aspectRatio}
          maxDisplayHeight={props.maxDisplayHeight}
          playing={state.playing}
          onPointerDown={activatePlayer}
          onPointerMove={handleChromePointerMove}
          onPointerLeave={handleChromePointerLeave}
          onFocus={activatePlayer}
          isFullscreen={isFullscreen()}
          onKeyCommand={keyCommand}
          enableHorizontalSeekShortcuts={props.enableHorizontalSeekShortcuts}
          bar={
            <ChromeBar
              container={containerElement()}
              fullscreenContainer={fullscreenContainer()}
              isCoarsePointer={isCoarsePointer()}
              muted={volumeState().muted}
              volume={volumeState().volume}
              size={props.chromeSize}
              onTogglePlay={togglePlay}
              onToggleMute={toggleMute}
              onVolumeChange={setVolume}
              onVolumeChangeEnd={finishVolumeChange}
              onSeek={(seconds) => seekInternal(seconds)}
              onToggleFullscreen={toggleFullscreen}
              qualityOptions={props.qualityOptions}
              selectedQualityId={props.selectedQualityId}
              onSelectQuality={(id) => {
                syncTime()
                props.onSelectQuality?.(id)
              }}
              onPlaybackRateChange={setPlaybackRate}
              onSettingsOpenChange={setChromePinned}
            />
          }
        >
          {renderVideo(handleControlledVideoClick)}

          <LoadOverlay
            status={state.status}
            buffering={overlayBuffering()}
            loadingLabel={loadingLabel()}
          />
        </ChromeShell>
      </PlayerStoreProvider>
    </Show>
  )
}
