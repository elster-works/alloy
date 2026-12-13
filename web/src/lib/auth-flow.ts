import { api } from "@/api/client"
import { t } from "@/i18n"
import { toast } from "@/ui/lib/toast"

import { clientLogger } from "./client-log"
import { errorMessage, messageFromUnknown } from "./error-message"
import { setSession } from "./session"

export function authCallbackUrl(path: string): string {
  return new URL(path, window.location.origin).toString()
}

interface AuthFlowOptions {
  /** Where to go once the session change is in place. */
  navigate?: () => Promise<void> | void
}

async function leaveSignedInState(options: AuthFlowOptions): Promise<void> {
  setSession(null)
  await options.navigate?.()
}

export async function completeSignOutFlow(
  options: AuthFlowOptions = {},
): Promise<void> {
  await api.signOut()
  await leaveSignedInState(options)
}

/**
 * Signs out and clears client state after the account itself was disabled or
 * deleted. That change already succeeded and the server may have ended the
 * session with it, so a failed sign-out is logged rather than reported.
 */
export async function completeAccountExitFlow(
  options: AuthFlowOptions = {},
): Promise<void> {
  try {
    await api.signOut()
  } catch (cause) {
    clientLogger.warn("[auth] Sign-out after account exit failed.", cause)
  }
  await leaveSignedInState(options)
}

export function reportAuthFlowFailure(
  action: string,
  fallbackMessage: string,
  cause: unknown,
): string {
  clientLogger.warn(`[auth] ${action} failed.`, cause)
  return fallbackMessage
}

function causeName(cause: unknown): string | null {
  return cause instanceof Error || cause instanceof DOMException
    ? cause.name
    : null
}

/** The person backed out (closed the passkey prompt, denied the provider). */
export function isAuthAttemptCancellation(cause: unknown): boolean {
  const name = causeName(cause)
  if (name === "AbortError" || name === "NotAllowedError") return true

  const message = messageFromUnknown(cause)?.toLowerCase()
  if (!message) return false

  return (
    message.includes("access_denied") ||
    message.includes("abort") ||
    message.includes("cancel") ||
    message.includes("not allowed") ||
    message.includes("timed out")
  )
}

export function toastAuthAttemptFailure(
  action: string,
  fallbackMessage: string,
  cause: unknown,
): void {
  clientLogger.warn(`[auth] ${action} failed.`, cause)
  if (isAuthAttemptCancellation(cause)) {
    toast.warning(t("Auth attempt cancelled."))
    return
  }
  // Server error bodies and fallbacks are English source strings; t()
  // localizes known messages and passes unknown ones through unchanged.
  toast.error(errorMessage(cause, fallbackMessage))
}
