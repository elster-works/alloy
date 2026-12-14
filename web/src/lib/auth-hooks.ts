import { createSignal } from "solid-js"

import { isApiError } from "@/api/client"

import { toastAuthAttemptFailure } from "./auth-flow"
import { AUTH_ERROR_CODES } from "./contracts"

/** Success navigates away or replaces the sign-in step. Only a failure unlocks it. */
export function useAuthAttempt(
  action: string,
  fallback: string,
  options: {
    onReactivationRequired?: () => void
    onFailure?: () => void | Promise<void>
  } = {},
) {
  const [pending, setPending] = createSignal(false)
  async function run(task: () => Promise<unknown>) {
    if (pending()) return
    setPending(true)
    try {
      await task()
    } catch (cause) {
      setPending(false)
      if (
        isApiError(cause, AUTH_ERROR_CODES.accountReactivationRequired) &&
        options.onReactivationRequired
      ) {
        options.onReactivationRequired()
        return
      }
      toastAuthAttemptFailure(action, fallback, cause)
      await options.onFailure?.()
    }
  }
  return { pending, run }
}
