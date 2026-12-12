import { t } from "@/i18n"

import type { DesktopLibrary, LocalCapture } from "./library"

// The host gives the selected origin short-lived, token-bearing loopback
// URLs. Never put them into a route, an API request or a diagnostic.
export function localMediaUrl(
  raw: string | null,
  id: string,
  kind: "thumbnail" | "media" | "export",
): string | undefined {
  if (!raw) return undefined
  const match =
    /^http:\/\/127\.0\.0\.1:([1-9]\d{3,4})\/(thumbnail|media|export)\/([A-Za-z0-9_-]+)\?token=[A-Za-z0-9_-]+$/.exec(
      raw,
    )
  if (
    !match ||
    Number(match[1]) < 1024 ||
    Number(match[1]) > 65535 ||
    match[2] !== kind ||
    match[3] !== id
  )
    return undefined
  return raw
}

/** The host persists non-destructive trims in source milliseconds. */
export function captureRange(capture: LocalCapture) {
  const startMs = capture.trimStartMs ?? 0
  const endMs = capture.trimEndMs ?? capture.durationMs
  if (!endMs || startMs < 0 || endMs <= startMs) return null
  return { startMs, endMs }
}

async function readFile(
  url: string | undefined,
  signal: AbortSignal,
): Promise<File> {
  const failure = t(
    "Couldn't read this capture. Refresh the library and try again.",
  )
  if (!url) throw new Error(failure)
  try {
    const response = await fetch(url, {
      signal,
      credentials: "omit",
      redirect: "error",
      referrerPolicy: "no-referrer",
      cache: "no-store",
    })
    if (!response.ok) throw new Error(failure)
    const blob = await response.blob()
    if (!blob.size) throw new Error(failure)
    // Keep host filenames and absolute paths out of multipart data.
    return new File([blob], "capture." + blob.type.split("/")[1], {
      type: blob.type,
    })
  } catch {
    throw new Error(failure)
  }
}

/** Materialize only the selected source. The existing editor owns the File
 * after this point and handles validation, trimming, visibility and upload. */
export async function captureFile(
  library: DesktopLibrary,
  capture: LocalCapture,
  signal: AbortSignal,
) {
  if (capture.kind === "screenshot") {
    return readFile(
      localMediaUrl(capture.mediaUrl, capture.id, "media"),
      signal,
    )
  }
  const range = captureRange(capture)
  if (!range) throw new Error(t("Could not read video metadata"))
  const result = await library.exportLibraryCapture({
    id: capture.id,
    segments: [range],
    allowServerTrim: false,
  })
  try {
    // A whole-file export may point straight to the original capture.
    const url = localMediaUrl(
      result.mediaUrl,
      result.id,
      result.id === capture.id ? "media" : "export",
    )
    return await readFile(url, signal)
  } finally {
    await library.releaseLibraryExport(result.id)
  }
}
