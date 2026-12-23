import { clientLogger } from "./client-log"

interface CopyTextOptions {
  action?: string
  dedupeKey?: string
}

const UNAVAILABLE = "Clipboard API is not available."

const loggedClipboardFailures = new Set<string>()

function logClipboardFailure(
  action: string,
  dedupeKey: string,
  cause: unknown,
) {
  if (loggedClipboardFailures.has(dedupeKey)) return
  loggedClipboardFailures.add(dedupeKey)
  clientLogger.warn(`[clipboard] Failed to ${action}.`, cause)
}

export async function copyTextToClipboard(
  text: string,
  options: CopyTextOptions = {},
): Promise<boolean> {
  const action = options.action ?? "copy text"
  const dedupeKey = options.dedupeKey ?? action
  const clipboard = globalThis.navigator?.clipboard

  if (!clipboard) {
    logClipboardFailure(action, dedupeKey, new Error(UNAVAILABLE))
    return false
  }

  try {
    await clipboard.writeText(text)
    return true
  } catch (cause) {
    logClipboardFailure(action, dedupeKey, cause)
    return false
  }
}

/**
 * Copies text that is still being worked out. Browsers accept a clipboard
 * write only during a user gesture, so call this from the click and let
 * `text` resolve later. Resolves false when the browser can't do that, the
 * write is refused, or `text` rejects; a plain copy from another click is
 * then the way out.
 */
export async function copyPendingTextToClipboard(
  text: Promise<string>,
  options: CopyTextOptions = {},
): Promise<boolean> {
  const action = options.action ?? "copy text"
  const dedupeKey = options.dedupeKey ?? action
  const blob = text.then((value) => new Blob([value], { type: "text/plain" }))
  let rejected = false
  blob.catch(() => {
    rejected = true
  })
  const clipboard = globalThis.navigator?.clipboard
  if (!clipboard || !("write" in clipboard) || !globalThis.ClipboardItem) {
    logClipboardFailure(action, dedupeKey, new Error(UNAVAILABLE))
    return false
  }

  try {
    await clipboard.write([new ClipboardItem({ "text/plain": blob })])
    return true
  } catch (cause) {
    // A text that never came is the caller's failure, not the clipboard's.
    if (!rejected) logClipboardFailure(action, dedupeKey, cause)
    return false
  }
}
