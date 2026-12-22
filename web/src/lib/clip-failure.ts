import { t } from "@/i18n"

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
 * A clip's stored failure reason in the user's language. Known English
 * sentences translate via the active catalog; unknown strings (such as an
 * encoder's own output) pass through unchanged.
 */
export function clipFailureText(
  reason: string | null | undefined,
): string | null {
  const text = reason?.trim()
  if (!text) return null
  for (const [pattern, format] of NUMBERED_REASONS) {
    const value = pattern.exec(text)?.[1]
    if (value !== undefined) return format(value)
  }
  return t(text)
}
