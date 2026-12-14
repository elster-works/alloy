import { api } from "@/api/client"
import type {
  Session,
  StartPasskeySignUpRequest,
  StartAccountRecoveryRequest,
} from "@/api/schema.gen"

import { createPasskeyCredential, getPasskeyAssertion } from "./passkeys"
import { setSession } from "./session"

/** Store the result before the caller navigates so route guards see the new session. */
function signedIn(session: Session) {
  setSession(session)
  return session
}

export async function signInWithPasskey() {
  const start = await api.startPasskeySignIn()
  const body = await getPasskeyAssertion(start)
  return signedIn(await api.finishPasskeySignIn({ body }))
}

export async function signUpWithPasskey(input: StartPasskeySignUpRequest) {
  const start = await api.startPasskeySignUp({
    body: { username: input.username, invite: input.invite || undefined },
  })
  const body = await createPasskeyCredential(start)
  return signedIn(await api.finishPasskeySignUp({ body }))
}

export async function enrollPasskey(token: string) {
  const start = await api.startPasskeyEnroll({ body: { token } })
  const body = await createPasskeyCredential(start)
  return signedIn(await api.finishPasskeyEnroll({ body }))
}

export async function recoverAccount(input: StartAccountRecoveryRequest) {
  const start = await api.startAccountRecovery({ body: input })
  const body = await createPasskeyCredential(start)
  const recovery = await api.finishAccountRecovery({ body })
  setSession(recovery.session)
  return recovery
}

export async function reactivateAccount() {
  return signedIn(await api.reactivateAccount())
}

export async function startOAuthSignIn(path: string) {
  const callbackURL = new URL(path, window.location.origin).toString()
  const { url } = await api.startOAuthSignIn({ body: { callbackURL } })
  window.location.assign(url)
}
