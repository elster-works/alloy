import { message, t } from "@/i18n"

/**
 * The reasons the server stores on a failed clip (`failureReason`). The API
 * sends them as English sentences without a code, so the sentence is the key.
 */
const KNOWN_REASONS: ReadonlySet<string> = new Set([
  // Uploads the server refused when they were complete.
  message("Storage quota exceeded"),
  message("Upload bytes are missing"),
  message("Upload content type did not match declared type"),
  message("Upload failed"),
  message("Upload size did not match declared size"),
  message("Upload ticket expired"),
  message("Upload ticket missing"),
  // Media processing.
  message("Animated images are not supported"),
  message("Clip is missing source media"),
  message("Could not determine media duration"),
  message("Empty image data"),
  message("Image content type did not match bytes"),
  message("Image dimensions are too large"),
  message("Invalid image dimensions"),
  message("Media processing cancelled for clip mutation"),
  message("Media processing failed"),
  message("Media processing interrupted by shutdown"),
  message("Missing video dimensions"),
  message("No video track found"),
  message("Processed screenshot exceeds storage quota"),
  message("Recording is missing source content type"),
  message("The trim range lies outside the media duration"),
  message("The uploaded file is not an MP4 video"),
  message("Thumbnail extraction failed transiently"),
  message("Trimmed clip is missing its committed cut"),
  message("Unsupported or invalid image data"),
  message("Uploaded screenshot is missing"),
  message("Uploaded source is missing"),
])

/** Reasons with a number in them, and the message that takes it. */
const NUMBERED_REASONS: readonly [
  pattern: RegExp,
  text: (value: string) => string,
][] = [
  [
    /^Media processing gave up after (\d+) attempts; the last one stopped without finishing$/,
    (count) =>
      t(
        "Media processing gave up after {count} attempts; the last one stopped without finishing",
        { count },
      ),
  ],
  [
    /^Screenshot exceeds ([\d.]+ MiB)$/,
    (limit) => t("Screenshot exceeds {limit}", { limit }),
  ],
  [
    /^Processed screenshot exceeds ([\d.]+ MiB)$/,
    (limit) => t("Processed screenshot exceeds {limit}", { limit }),
  ],
]

/**
 * A clip's stored failure reason in the user's language. A reason this build
 * doesn't know, such as an encoder's own output, is shown as the server
 * wrote it.
 */
export function clipFailureText(
  reason: string | null | undefined,
): string | null {
  const text = reason?.trim()
  if (!text) return null
  if (KNOWN_REASONS.has(text)) return t(text)
  for (const [pattern, format] of NUMBERED_REASONS) {
    const value = pattern.exec(text)?.[1]
    if (value !== undefined) return format(value)
  }
  return text
}
