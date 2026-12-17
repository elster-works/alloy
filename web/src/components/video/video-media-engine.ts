import { createEffect, createMemo, createSignal } from "solid-js"

import { canPlayContainer, canPlaySource } from "@/lib/media-capability"
import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"

export interface RenditionSource {
  name: string
  hdr?: boolean
  /**
   * Encoded frame height. Tiers that carry one are the renditions the
   * automatic pick chooses from; the raw upload leaves it unset and plays
   * only when chosen from the menu or when no rendition can play.
   */
  height?: number
  url: string
  /**
   * RFC 6381 codec string. Null for a local file, whose codecs are unknown:
   * its container alone decides whether it is offered.
   */
  codecs: string | null
  /** Container MIME type, e.g. "video/mp4". */
  contentType: string
}

export type RenditionPlayback = ReturnType<typeof resolvePlayback> & {
  /**
   * True when the viewer chose the tier from the quality menu. Pinned tiers
   * opt out of stall-based downgrades; fatal media errors still step down.
   */
  pinned: boolean
  /** Called when the active tier fails and a lower playable tier exists. */
  onFallback: (name: string) => void
  /**
   * Receives the height, in device pixels, the video is shown at: once the
   * player has laid out (while `pending`), and again on entering fullscreen.
   */
  onDisplayHeight?: (deviceHeight: number, fullscreen: boolean) => void
}

/** Inputs to the automatic tier pick. */
export interface AutoPick {
  /** Device pixels the video is shown at; null until the player measured. */
  targetHeight: number | null
  /** The viewer asked browsers to save data: take the lowest tier. */
  saveData: boolean
}

/**
 * A tier a few percent short of the target still counts as sharp enough, so
 * a box that rounds to 726 device pixels does not pull in 1080p.
 */
const AUTO_PICK_SLACK = 1.05

/** Consecutive `waiting` events within the window that trigger a downgrade. */
const STALL_EVENT_LIMIT = 4
const STALL_EVENT_WINDOW_MS = 30_000
/** Playback frozen for this long while playing triggers a downgrade. */
const STALL_FREEZE_MS = 5_000
const STALL_POLL_MS = 1_000
/** Buffer misses right after a seek are normal, not a bandwidth signal. */
const SEEK_GRACE_MS = 1_000

/**
 * Capability-filtered tiers plus the effective active tier: the selected
 * name when playable, else the automatic pick, else null. Shared by the
 * engine and the player's quality menu so the highlight always matches what
 * actually plays.
 *
 * With `auto`, the automatic pick is the smallest rendition (a tier with a
 * height) of the display's dynamic range that is tall enough for the target,
 * or the tallest when none is. It is `pending` until the target is known.
 * Without renditions, or without `auto`, it is the first playable tier of
 * the display's range.
 */
export function resolvePlayback(
  sources: RenditionSource[],
  selected: string,
  preferHDR: boolean,
  auto?: AutoPick,
) {
  const playable = sources.filter((source) =>
    source.codecs === null
      ? canPlayContainer(source.contentType)
      : canPlaySource(source.contentType, source.codecs),
  )
  const chosen = playable.find((source) => source.name === selected)
  const renditions = playable.filter((source) => source.height !== undefined)
  const pending =
    !chosen &&
    auto !== undefined &&
    renditions.length > 0 &&
    auto.targetHeight === null &&
    !auto.saveData
  const active = pending
    ? null
    : (chosen ??
      (auto ? autoPick(renditions, preferHDR, auto) : undefined) ??
      playable.find((source) => Boolean(source.hdr) === preferHDR) ??
      playable[0] ??
      null)
  // Prefer a same-quality SDR fallback when HDR decoding fails. Never
  // automatically switch an SDR selection back to an HDR file.
  const fallback = active
    ? playable
        .slice(playable.indexOf(active) + 1)
        .find((source) => active.hdr || !source.hdr)
    : undefined
  return { playable, active, fallback, pending }
}

function autoPick(
  renditions: RenditionSource[],
  preferHDR: boolean,
  { targetHeight, saveData }: AutoPick,
): RenditionSource | undefined {
  const inRange = renditions.filter(
    (source) => Boolean(source.hdr) === preferHDR,
  )
  const pool = inRange.length > 0 ? inRange : renditions
  const heights = pool.map((source) => source.height ?? 0)
  const sharpEnough = heights.filter(
    (height) => height * AUTO_PICK_SLACK >= (targetHeight ?? 0),
  )
  const height = saveData
    ? Math.min(...heights)
    : sharpEnough.length > 0
      ? Math.min(...sharpEnough)
      : Math.max(...heights)
  // Ties (two codecs of one height) keep the ladder's order.
  return pool.find((source) => source.height === height)
}

/**
 * Resolve what the <video> element should actually play. File sources map to
 * an object URL; URL sources with renditions play the selected tier, falling
 * back to the best playable tier if the selection is missing or unplayable.
 * Two signals step down one playable tier (never up, fireshare-style): a
 * fatal media error routed through `onMediaError`, and — unless the viewer
 * pinned a tier — repeated buffering or a multi-second freeze during
 * playback. `mediaKey` identifies the element's effective media: it changes
 * exactly when the element will reload, so the player can capture resume
 * state. It is null while the automatic pick waits for the display size.
 */
export function useMediaEngine(
  source: () => string | File,
  video: () => HTMLVideoElement | undefined,
  renditionPlayback: () => RenditionPlayback | null | undefined,
) {
  const [objectUrl, setObjectUrl] = createSignal<string | null>(null)
  const [switchingRendition, setSwitchingRendition] = createSignal(false)

  // Object URL lifecycle for local File sources.
  createEffect(source, (current) => {
    if (typeof current === "string") {
      setObjectUrl(null)
      return
    }
    const url = createObjectUrl(current, "media source URL")
    setObjectUrl(url)
    return () => revokeObjectUrl(url, "media source URL")
  })

  const playback = createMemo(() =>
    typeof source() === "string" ? renditionPlayback() : null,
  )
  const sourcesKey = createMemo(
    () =>
      playback()
        ?.playable.map((tier) => tier.url)
        .join("|") ?? "",
  )
  const activeUrl = createMemo(() => playback()?.active?.url ?? null)

  const onMediaError = () => {
    const current = playback()
    if (!current?.fallback) return false
    current.onFallback(current.fallback.name)
    return true
  }

  // Stall-based downgrade: repeated `waiting` events within a rolling window,
  // or playback frozen for several seconds, both signal that the active tier
  // outruns the connection. Suppressed for pinned tiers and around seeks
  // (keyframe-aligned buffer misses are normal), and paused in hidden tabs
  // where browsers throttle media on purpose.
  const stallFallbackName = createMemo(() => {
    const current = playback()
    return current?.pinned ? null : (current?.fallback?.name ?? null)
  })
  // Its own memo, so a rebuilt playback config with the same callback
  // doesn't restart the stall counters.
  const fallbackCallback = createMemo(() => playback()?.onFallback)
  createEffect(
    () => ({
      fallbackName: stallFallbackName(),
      url: activeUrl(),
      onFallback: fallbackCallback(),
    }),
    ({ fallbackName, url, onFallback }) => {
      if (!fallbackName || !url || !onFallback) return
      const element = video()
      if (!element) return

      const stepDown = () => onFallback(fallbackName)

      let lastSeekAt = 0
      const onSeeking = () => {
        lastSeekAt = Date.now()
      }
      const waitingTimestamps: number[] = []
      const onWaiting = () => {
        if (element.paused || element.seeking) return
        const now = Date.now()
        if (now - lastSeekAt < SEEK_GRACE_MS) return
        waitingTimestamps.push(now)
        while (
          waitingTimestamps.length > 0 &&
          now - waitingTimestamps[0] > STALL_EVENT_WINDOW_MS
        ) {
          waitingTimestamps.shift()
        }
        if (waitingTimestamps.length >= STALL_EVENT_LIMIT) stepDown()
      }
      element.addEventListener("seeking", onSeeking)
      element.addEventListener("waiting", onWaiting)

      let lastTime = element.currentTime
      let frozenSince: number | null = null
      const poll = window.setInterval(() => {
        if (
          element.paused ||
          element.ended ||
          element.seeking ||
          document.hidden ||
          element.currentTime !== lastTime
        ) {
          lastTime = element.currentTime
          frozenSince = null
          return
        }
        frozenSince ??= Date.now()
        if (Date.now() - frozenSince >= STALL_FREEZE_MS) stepDown()
      }, STALL_POLL_MS)

      return () => {
        element.removeEventListener("seeking", onSeeking)
        element.removeEventListener("waiting", onWaiting)
        window.clearInterval(poll)
      }
    },
  )

  // Surface a loading state while the element reloads for a rendition change
  // within the same source set (manual pin or a fallback step-down). New
  // clips reset load state through the player's mediaKey handling instead.
  let prevActive: { key: string; url: string } | null = null
  createEffect(
    () => ({ url: activeUrl(), key: sourcesKey() }),
    ({ url, key }) => {
      const previous = prevActive
      prevActive = url ? { key, url } : null
      if (!url || !previous || previous.key !== key || previous.url === url) {
        setSwitchingRendition(false)
        return
      }
      setSwitchingRendition(true)
      const element = video()
      const finish = () => setSwitchingRendition(false)
      const timer = window.setTimeout(finish, 5000)
      element?.addEventListener("canplay", finish, { once: true })
      return () => {
        window.clearTimeout(timer)
        element?.removeEventListener("canplay", finish)
      }
    },
  )

  // While the automatic pick waits for the display size the element gets no
  // source at all, so it fetches nothing it would drop a moment later.
  const pending = createMemo(() => playback()?.pending ?? false)
  const src = createMemo(() => {
    const current = source()
    if (typeof current !== "string") return objectUrl()
    return pending() ? null : (activeUrl() ?? current)
  })

  /** Null while the pick is pending: there is no media to key yet. */
  const mediaKey = createMemo(() => {
    if (pending()) return null
    const url = src()
    if (url === null) return "file"
    const kind = typeof source() === "string" ? "url" : "file"
    return `${kind}:${url}`
  })

  return {
    src,
    mediaKey,
    onMediaError,
    switchingRendition: () => activeUrl() !== null && switchingRendition(),
  }
}
