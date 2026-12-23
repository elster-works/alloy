import { createEffect, createMemo, createSignal, type Accessor } from "solid-js"

import { createMediaCache } from "./media-cache"
import { mediaEvent, withLoadedVideo } from "./video-events"

/** Frames sampled across the whole source. */
export const FRAME_COUNT = 14
/** Rendered frame height; tiles are under 50 CSS px tall at 2x density. */
const FRAME_HEIGHT_PX = 96
/** Keep completed filmstrips bounded when a page visits many editors. */
const MAX_FILMSTRIP_CACHE_ENTRIES = 8
/** A seek that never lands (a stalled network) ends the strip. */
const SEEK_TIMEOUT_MS = 15_000

export interface FilmstripFrame {
  /** Position of the frame on the player's zero-based timeline. */
  timeMs: number
  /** Small JPEG data URL. */
  url: string
}

type MediaFilmstripStatus = "idle" | "loading" | "ready" | "error"

interface MediaFilmstripState {
  status: MediaFilmstripStatus
  /** Frames in time order; fills in while the strip loads. */
  frames: FilmstripFrame[]
}

type FilmstripRequest = { url: string; key: string; durationMs: number }

const IDLE_FILMSTRIP: MediaFilmstripState = { status: "idle", frames: [] }
const filmstripCache = createMediaCache<FilmstripFrame[]>(
  MAX_FILMSTRIP_CACHE_ENTRIES,
)

/**
 * Loads a strip of video frames for a trimmer. A hidden video element seeks
 * to even sample points and each frame is drawn to a canvas, so any source
 * the player can play gives a strip. A source the browser can't play ends
 * in `error` with an empty strip.
 */
export function useMediaFilmstrip(
  mediaUrl: Accessor<string | null>,
  cacheKey: Accessor<string | null>,
  durationMs: Accessor<number>,
): Accessor<MediaFilmstripState> {
  const request = createMemo<FilmstripRequest | null>(
    () => {
      const url = mediaUrl()
      const key = cacheKey()
      // Whole milliseconds, so a sub-millisecond refinement can't restart a
      // load whose key it wouldn't change.
      const sourceDurationMs = Math.round(durationMs())
      return url && key && sourceDurationMs > 0
        ? {
            url,
            key: `${key}:${sourceDurationMs}`,
            durationMs: sourceDurationMs,
          }
        : null
    },
    { equals: (a, b) => a?.key === b?.key && a?.url === b?.url },
  )
  const [loaded, setLoaded] = createSignal<{
    key: string
    filmstrip: MediaFilmstripState
  } | null>(null)

  createEffect(request, (next) => {
    if (!next || filmstripCache.get(next.key)) return
    const { key } = next
    const controller = new AbortController()
    const frames: FilmstripFrame[] = []
    const publish = (status: MediaFilmstripStatus) => {
      if (controller.signal.aborted) return
      if (status === "ready") filmstripCache.set(key, frames)
      setLoaded({ key, filmstrip: { status, frames: frames.slice() } })
    }
    void loadFilmstrip(
      next.url,
      next.durationMs,
      controller.signal,
      (frame) => {
        frames.push(frame)
        publish("loading")
      },
    ).then(
      () => publish("ready"),
      () => publish("error"),
    )
    return () => controller.abort()
  })

  return createMemo(() => {
    const current = request()
    if (!current) return IDLE_FILMSTRIP
    const state = loaded()
    // A new source starts over from its cached strip, or from nothing.
    if (state?.key === current.key) return state.filmstrip
    const cached = filmstripCache.get(current.key)
    return cached
      ? { status: "ready", frames: cached }
      : { status: "loading", frames: [] }
  })
}

async function loadFilmstrip(
  mediaUrl: string,
  durationMs: number,
  signal: AbortSignal,
  onFrame: (frame: FilmstripFrame) => void,
): Promise<void> {
  return withLoadedVideo(
    mediaUrl,
    { signal, timeoutMs: SEEK_TIMEOUT_MS },
    async (video) => {
      const width = video.videoWidth
      const height = video.videoHeight
      if (!width || !height) throw new Error("Source has no video track")
      const canvas = document.createElement("canvas")
      try {
        canvas.height = FRAME_HEIGHT_PX
        canvas.width = Math.max(
          1,
          Math.round((FRAME_HEIGHT_PX * width) / height),
        )
        const context = canvas.getContext("2d")
        if (!context) throw new Error("Canvas is unavailable")

        const stepMs = durationMs / FRAME_COUNT
        for (let index = 0; index < FRAME_COUNT; index++) {
          const timeMs = (index + 0.5) * stepMs
          video.currentTime = timeMs / 1000
          await mediaEvent(video, "seeked", SEEK_TIMEOUT_MS, signal)
          context.drawImage(video, 0, 0, canvas.width, canvas.height)
          onFrame({ timeMs, url: canvas.toDataURL("image/jpeg", 0.72) })
        }
      } finally {
        canvas.width = canvas.height = 0
      }
    },
  )
}
