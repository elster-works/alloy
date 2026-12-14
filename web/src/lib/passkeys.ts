import { api } from "@/api/client"
import type {
  Passkey,
  WebAuthnAuthenticationOptions,
  WebAuthnAuthenticationVerifyRequest,
  WebAuthnRegistrationOptions,
  WebAuthnRegistrationVerifyRequest,
} from "@/api/schema.gen"

/**
 * The browser half of WebAuthn. The server sends the standard JSON form of
 * the options (`challengeId` + `options`) and takes the standard JSON form of
 * the credential back, so the browser's own `parse*FromJSON` and `toJSON` do
 * all the encoding; no WebAuthn library is needed.
 */

/** Runs a passkey registration ceremony for server-made creation options. */
export async function createPasskeyCredential({
  options,
  challengeId,
}: WebAuthnRegistrationOptions): Promise<WebAuthnRegistrationVerifyRequest> {
  if (typeof options.challenge !== "string") {
    throw new TypeError("The server sent invalid passkey options.")
  }
  const credential = await navigator.credentials.create({
    publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options),
  })
  if (!(credential instanceof PublicKeyCredential)) {
    throw new DOMException("No passkey was created.", "NotAllowedError")
  }
  return { challengeId, response: { ...credential.toJSON() } }
}

/** Runs a passkey sign-in ceremony for server-made request options. */
export async function getPasskeyAssertion({
  options,
  challengeId,
}: WebAuthnAuthenticationOptions): Promise<WebAuthnAuthenticationVerifyRequest> {
  if (typeof options.challenge !== "string") {
    throw new TypeError("The server sent invalid passkey options.")
  }
  const credential = await navigator.credentials.get({
    publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options),
  })
  if (!(credential instanceof PublicKeyCredential)) {
    throw new DOMException("No passkey was selected.", "NotAllowedError")
  }
  return { challengeId, response: { ...credential.toJSON() } }
}

/** Adds a passkey to the signed-in account, named by the user or not. */
export async function addPasskeyWithLabel(input: {
  label?: string | null
}): Promise<Passkey> {
  const start = await api.startMyPasskeyRegistration()
  const registration = await createPasskeyCredential(start)
  const name = input.label?.trim()
  return api.createMyPasskey({
    body: { ...registration, name: name || null },
  })
}
