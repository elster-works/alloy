import { useNavigate } from "@solidjs/router"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { toast } from "@/ui/lib/toast"

import { clientLogger } from "./client-log"
import { errorMessage, messageFromUnknown } from "./error-message"
import { setSession } from "./session"

// Navigate in the same turn as the session change, before the route guard runs.
export async function signOut(navigate: () => void) {
  await api.signOut()
  setSession(null)
  navigate()
}

export function useSignOut() {
  const navigate = useNavigate()

  return async function onSignOut() {
    try {
      await signOut(() => navigate("/login", { replace: true }))
    } catch (cause) {
      toast.error(
        reportAuthFlowFailure("sign-out", t("Couldn't sign out"), cause),
      )
    }
  }
}

/** The account was already disabled or deleted. Its session may have ended with it. */
export async function signOutAfterAccountExit(navigate: () => void) {
  try {
    await api.signOut()
  } catch (cause) {
    clientLogger.warn("[auth] Sign-out after account exit failed.", cause)
  }
  setSession(null)
  navigate()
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
