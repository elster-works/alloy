import {
  createEffect,
  createMemo,
  createSignal,
  merge,
  onSettled,
  Show,
} from "solid-js"

import { t } from "@/i18n"
import { errorMessage, isAbortError } from "@/lib/error-message"
import { applyPlayerVolume, usePlayerVolume } from "@/lib/player-volume"
import { useMediaQuery } from "@/ui/hooks/use-media-query"

import { useMediaEngine } from "./video-media-engine"
import { useVideoPlayerControls } from "./video-player-controls"
import {
  type PlaybackFlags,
  usePlaybackEvents,
} from "./video-player-core-events"
import { useFrameLoop, useVideoChromeVisibility } from "./video-player-hooks"
import { createScrubSeek } from "./video-player-scrub"
import {
  BareShell,
  ChromeBar,
  ChromeShell,
  LoadOverlay,
} from "./video-player-shell"
import { createPlayerStore, PlayerStoreProvider } from "./video-player-store"
import { readPlaybackClock } from "./video-player-timeline"
import type { VideoMouseEvent, VideoPlayerProps } from "./video-player-types"
import { VideoFrame } from "./video-player-video"
import { createPlayThresholdTracker } from "./video-player-view"
import { mediaErrorMessage, sourceKey } from "./video-source"

export { useExternalVideoVolume, VolumeControl } from "./video-volume-control"

export function VideoPlayer(input: VideoPlayerProps) {
  const props = merge(
    {
      controls: true,
      autoPlay: false,
      chromeSize: "default" as const,
      enableHorizontalSeekShortcuts: true,
    },
    input,
  )
  const identity = createMemo(
    () => props.sourceIdentity ?? sourceKey(props.src),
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
    () => props.src,
    getVideo,
    () => props.renditionPlayback,
  )
  const volumeState = usePlayerVolume()
  const flags: PlaybackFlags = {
    playRequestId: 0,
    ended: false,
    wantsPlay: false,
  }
  let bufferingTimer: number | null = null

  const isCoarsePointer = useMediaQuery("(pointer: coarse)")
  const chrome = useVideoChromeVisibility(
    store,
    getContainer,
    isCoarsePointer,
    () => props.autoPlay,
  )

  const readClock = (element: HTMLVideoElement) =>
    readPlaybackClock(element, props.durationHint)
  const readDuration = () => (video ? readClock(video).duration : 0)
  const readCurrentTime = () => (video ? readClock(video).currentTime : 0)

  const trackPlayback = createPlayThresholdTracker()
  // Declared before the clock syncs, which leave the playhead to a drag.
  let scrubbing = () => false
  const syncClock = () => {
    if (!video || scrubbing()) return
    const clock = readClock(video)
    store.set({ currentTime: clock.currentTime, duration: clock.duration })
    props.onTimeUpdate?.(clock.currentTime)
  }
  const syncTime = () => {
    if (!video || scrubbing()) return
    const clock = readClock(video)
    store.set({ currentTime: clock.currentTime, duration: clock.duration })
    props.onTimeUpdate?.(clock.currentTime)
    if (
      props.onPlayThreshold &&
      trackPlayback(identity(), video.played, clock)
    ) {
      props.onPlayThreshold()
    }
  }

  // The buffered range around the playhead: after a seek the last range is
  // often somewhere else entirely.
  const syncBuffered = () => {
    if (!video) return
    const { buffered, currentTime } = video
    for (let i = 0; i < buffered.length; i++) {
      const start = buffered.start(i)
      const end = buffered.end(i)
      // A playhead parked on a range's end still reads as inside it.
      if (currentTime < start || currentTime > end + 0.1) continue
      const clock = readClock(video)
      store.set({
        bufferedStart: clock.clamp(start),
        bufferedEnd: clock.clamp(end),
      })
      return
    }
    store.set({ bufferedStart: 0, bufferedEnd: 0 })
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
      element.currentTime = 0
      store.set({ currentTime: 0 })
    }
    flags.ended = false
    flags.wantsPlay = true
    const requestId = flags.playRequestId + 1
    flags.playRequestId = requestId
    try {
      await element.play()
    } catch (err) {
      // A source switch aborts the request, and the new source resumes it.
      if (requestId !== flags.playRequestId || isAbortError(err)) {
        return
      }
      flags.wantsPlay = false
      if (!reportBlocked) return
      showPlaybackError(errorMessage(err, t("Playback failed")))
    }
  }

  const pauseInternal = () => {
    flags.playRequestId += 1
    flags.wantsPlay = false
    video?.pause()
  }

  const seekInternal = (targetSec: number, keepPlaying?: boolean) => {
    if (!video) return
    const clock = readClock(video)
    const clamped = clock.clamp(Number.isFinite(targetSec) ? targetSec : 0)
    video.currentTime = clamped
    flags.ended = clock.duration > 0 && clamped >= clock.duration - 0.01
    store.set({ posterHeld: false, currentTime: clamped })
    props.onTimeUpdate?.(clamped)
    if (keepPlaying ?? !video.paused) void playInternal()
  }

  const scrub = createScrubSeek({
    video: getVideo,
    clamp: (seconds) =>
      video
        ? readClock(video).clamp(Number.isFinite(seconds) ? seconds : 0)
        : 0,
    show: (seconds) => {
      store.set({ posterHeld: false, currentTime: seconds })
      props.onTimeUpdate?.(seconds)
    },
    pause: pauseInternal,
    seek: seekInternal,
  })
  scrubbing = scrub.active

  // Volume changes from other players or tabs land through the shared store.
  // `muted` and `volume` are element properties; the markup can't set them.
  createEffect(volumeState, (value) => {
    if (video) applyPlayerVolume(video, value)
  })

  useFrameLoop(() => state.playing, syncClock)

  // The rendition pick waits for the size the video is shown at. It is
  // measured once the player has laid out, for each source it waits on, and
  // again on entering fullscreen, where a larger tier may be worth it.
  const reportDisplayHeight = (fullscreen: boolean) => {
    props.renditionPlayback?.onDisplayHeight?.(
      displayDeviceHeight(container, props.aspectRatio, fullscreen),
      fullscreen,
    )
  }
  let disposed = false
  onSettled(() => () => {
    disposed = true
  })
  const {
    keyCommand,
    setPlaybackRate,
    setVolume,
    finishVolumeChange,
    fullscreenContainer,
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
    setChromeVisible: chrome.setChromeVisible,
    video: getVideo,
    wantsPlay: () => flags.wantsPlay,
    onFullscreenChange: (fullscreen) => {
      if (fullscreen) reportDisplayHeight(true)
    },
  })

  createEffect(
    () => props.renditionPlayback?.pending ?? false,
    (pending) => {
      if (!pending) return
      // Handler work: it reads the current props and lays out the page.
      queueMicrotask(() => {
        if (!disposed && props.renditionPlayback?.pending) {
          reportDisplayHeight(false)
        }
      })
    },
  )

  // The video itself takes no focus, so clicking it focuses the player, whose
  // shortcuts then work.
  const focusPlayer = () => container?.focus({ preventScroll: true })

  // Without the chrome, a click on the video is the host's own play control:
  // the trimmer's keeps playback inside the cut. Space and K use it too.
  const bareKeyCommand = {
    ...keyCommand,
    togglePlay: () => {
      if (props.onVideoClick) video?.click()
      else togglePlay()
    },
  }

  const {
    handleLoadedMetadata,
    handleTimeUpdate,
    handleEnded,
    markFrameRendered,
  } = usePlaybackEvents(props, {
    store,
    video: getVideo,
    identity,
    mediaKey: engine.mediaKey,
    isCoarsePointer,
    flags,
    setPlayingState,
    clearBuffering,
    clearChromeHideTimer: chrome.clearChromeHideTimer,
    syncTime,
    syncBuffered,
    playInternal,
    // A drag belongs to the media it started on.
    onSourceChange: scrub.cancel,
  })

  const handleControlledVideoClick = (event: VideoMouseEvent) => {
    props.onVideoClick?.(event)
    if (isCoarsePointer()) {
      chrome.toggleTouchControls()
    } else {
      chrome.setChromeVisible(true)
      togglePlay()
    }
  }

  const loadingLabel = () =>
    engine.switchingRendition() ? t("Loading quality...") : undefined
  const overlayBuffering = () => state.buffering || engine.switchingRendition()

  const setVideo = (element: HTMLVideoElement) => {
    video = element
    // The element starts at the shared volume; the effect above follows
    // later changes.
    applyPlayerVolume(element)
  }
  const setContainer = (element: HTMLDivElement) => {
    container = element
    setContainerElement(element)
  }

  const renderVideo = (onClick?: (event: VideoMouseEvent) => void) => (
    <VideoFrame
      videoRef={setVideo}
      mediaUrl={engine.src()}
      poster={props.poster}
      posterSrcSet={props.posterSrcSet}
      posterSizes={props.posterSizes}
      posterBlurHash={props.posterBlurHash}
      fallbackSeed={props.fallbackSeed ?? identity()}
      aspectRatio={props.aspectRatio}
      placeholderVisible={!state.hasRenderedFrame}
      posterVisible={
        Boolean(props.poster) && (state.posterHeld || !state.hasRenderedFrame)
      }
      onPointerDown={focusPlayer}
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
      onPlay={() => {
        flags.wantsPlay = true
        setPlayingState(true)
      }}
      onPause={(event) => {
        // Someone paused loaded media. An element that pauses itself to
        // load another source has not been asked to stop.
        if (event.currentTarget.readyState >= HTMLMediaElement.HAVE_METADATA)
          flags.wantsPlay = false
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

  return (
    <Show
      when={props.controls}
      fallback={
        <BareShell
          containerRef={setContainer}
          class={props.class}
          status={state.status}
          buffering={overlayBuffering()}
          loadingLabel={loadingLabel()}
          aspectRatio={props.aspectRatio}
          maxDisplayHeight={props.maxDisplayHeight}
          onKeyCommand={bareKeyCommand}
          enableHorizontalSeekShortcuts={props.enableHorizontalSeekShortcuts}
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
          onPointerMove={chrome.handlePointerMove}
          onPointerLeave={chrome.handlePointerLeave}
          isFullscreen={fullscreenContainer() !== null}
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
              scrub={scrub}
              onToggleFullscreen={toggleFullscreen}
              qualityOptions={props.qualityOptions}
              selectedQualityId={props.selectedQualityId}
              onSelectQuality={(id) => {
                syncTime()
                props.onSelectQuality?.(id)
              }}
              onPlaybackRateChange={setPlaybackRate}
              onSettingsOpenChange={chrome.setChromePinned}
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

/**
 * Device pixels of the height the video fills: the player box (or the
 * screen in fullscreen) letterboxed to the media's aspect ratio. Before the
 * box has a size, the viewport stands in for it.
 */
function displayDeviceHeight(
  container: HTMLElement | undefined,
  aspectRatio = 16 / 9,
  fullscreen: boolean,
): number {
  // Layout sizes, not the bounding box: an opening dialog may be scaled.
  const box = fullscreen
    ? { width: screen.width, height: screen.height }
    : container && container.clientHeight > 0
      ? { width: container.clientWidth, height: container.clientHeight }
      : { width: window.innerWidth, height: window.innerHeight }
  const height = Math.min(box.height, box.width / aspectRatio)
  return Math.round(height * (window.devicePixelRatio || 1))
}
