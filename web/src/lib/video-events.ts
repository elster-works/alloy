import { t } from "@/i18n"

import { requireObjectUrl, revokeObjectUrl } from "./object-url"

/** Detach the element's source and abort any in-flight loading. */
export function teardownVideoElement(video: HTMLVideoElement): void {
  video.removeAttribute("src")
  try {
    video.load()
  } catch {
    // Some mobile browsers throw while tearing down blob-backed media.
  }
}

/** Load a temporary video for metadata or frame reads and release it even on cancellation. */
export async function withLoadedVideo<Result>(
  source: string | File,
  options: {
    timeoutMs: number
    signal?: AbortSignal
    preload?: "metadata" | "auto"
  },
  read: (video: HTMLVideoElement) => Result | Promise<Result>,
): Promise<Result> {
  const { signal, timeoutMs, preload = "auto" } = options
  signal?.throwIfAborted()
  const video = document.createElement("video")
  video.preload = preload
  video.muted = true
  video.playsInline = true
  const local = typeof source !== "string"
  const url = local ? requireObjectUrl(source, "video file URL") : source
  try {
    if (!local) {
      // Canvas reads require CORS for cross-origin HTTP video.
      const { protocol, origin } = new URL(url, window.location.href)
      if (
        (protocol === "http:" || protocol === "https:") &&
        origin !== window.location.origin
      ) {
        video.crossOrigin = "use-credentials"
      }
    }
    video.src = url
    if (preload === "metadata") video.load()
    await mediaEvent(video, "loadedmetadata", timeoutMs, signal)
    return await read(video)
  } finally {
    if (local) revokeObjectUrl(url, "video file URL")
    teardownVideoElement(video)
  }
}

/** Resolves on the media event; rejects on an error, a stall or an abort. */
export function mediaEvent(
  video: HTMLVideoElement,
  type: "loadedmetadata" | "loadeddata" | "seeked",
  timeoutMs: number,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const timer = window.setTimeout(() => {
      const message =
        type === "loadedmetadata"
          ? t("Timed out while reading video metadata")
          : `Timed out waiting for ${type}`
      finish(new Error(message))
    }, timeoutMs)
    const done = () => finish(null)
    const failed = () => {
      const fallback =
        type === "loadedmetadata"
          ? t("Could not read video metadata")
          : "Could not decode the video"
      const message = video.error?.message
      finish(
        new Error(
          message
            ? t("{fallback}: {message}", { fallback, message })
            : fallback,
        ),
      )
    }
    const aborted = () => finish(signal?.reason)
    function finish(error: unknown) {
      window.clearTimeout(timer)
      video.removeEventListener(type, done)
      video.removeEventListener("error", failed)
      signal?.removeEventListener("abort", aborted)
      if (error) reject(error)
      else resolve()
    }
    if (signal?.aborted) {
      aborted()
      return
    }
    video.addEventListener(type, done, { once: true })
    video.addEventListener("error", failed, { once: true })
    signal?.addEventListener("abort", aborted, { once: true })
  })
}
