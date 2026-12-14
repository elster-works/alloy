import { mediaEvent, withLoadedVideo } from "@/lib/video-events"

const MAX_FRAME_DIMENSION = 512
const FRAME_JPEG_QUALITY = 0.85
const METADATA_TIMEOUT_MS = 10_000
const SEEK_TIMEOUT_MS = 5_000
const VIDEO_SAMPLE_FRACTIONS = [0.15, 0.4, 0.65, 0.85]

/**
 * Small JPEG frames of a picked file for `identifyGame`: up to four spread
 * over a video, or the image itself, with the longest side at most 512 px.
 * Rejects when the browser can't decode the file or `signal` aborts.
 */
export async function extractIdentificationFrames(
  file: File,
  contentType: string,
  signal: AbortSignal,
): Promise<Blob[]> {
  signal.throwIfAborted()
  if (contentType.startsWith("image/")) {
    const bitmap = await createImageBitmap(file)
    try {
      signal.throwIfAborted()
      return [await renderJpeg(bitmap, bitmap.width, bitmap.height)]
    } finally {
      bitmap.close()
    }
  }
  return withLoadedVideo(
    file,
    { signal, timeoutMs: METADATA_TIMEOUT_MS },
    async (video) => {
      const width = video.videoWidth
      const height = video.videoHeight
      if (!width || !height) return []

      const frames: Blob[] = []
      for (const seconds of sampleTimes(video.duration)) {
        // Seeking to the current position fires no `seeked`.
        if (Math.abs(video.currentTime - seconds) > 0.01) {
          const seeked = mediaEvent(video, "seeked", SEEK_TIMEOUT_MS, signal)
          video.currentTime = seconds
          await seeked
        } else if (video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA) {
          await mediaEvent(video, "loadeddata", SEEK_TIMEOUT_MS, signal)
        }
        signal.throwIfAborted()
        frames.push(await renderJpeg(video, width, height))
      }
      return frames
    },
  )
}

function sampleTimes(durationSeconds: number): number[] {
  if (!Number.isFinite(durationSeconds) || durationSeconds <= 0) return [0]
  // The last frame of a file often doesn't decode; stay just before it.
  const last = Math.max(0, durationSeconds - 0.05)
  const fractions =
    durationSeconds < 1
      ? [0.5]
      : durationSeconds < 2.5
        ? [0.25, 0.75]
        : VIDEO_SAMPLE_FRACTIONS
  return fractions.map((fraction) => Math.min(durationSeconds * fraction, last))
}

async function renderJpeg(
  source: CanvasImageSource,
  sourceWidth: number,
  sourceHeight: number,
): Promise<Blob> {
  const scale = Math.min(
    1,
    MAX_FRAME_DIMENSION / Math.max(sourceWidth, sourceHeight, 1),
  )
  const canvas = document.createElement("canvas")
  canvas.width = Math.max(1, Math.round(sourceWidth * scale))
  canvas.height = Math.max(1, Math.round(sourceHeight * scale))
  try {
    const context = canvas.getContext("2d")
    if (!context) throw new Error("Canvas is unavailable")
    context.drawImage(source, 0, 0, canvas.width, canvas.height)
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/jpeg", FRAME_JPEG_QUALITY),
    )
    if (!blob) throw new Error("Could not encode the frame")
    return blob
  } finally {
    canvas.width = canvas.height = 0
  }
}
