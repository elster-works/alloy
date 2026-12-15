import type { SearchParams } from "@solidjs/router"

import type { AuthorizeDeviceRequest } from "@/api/schema.gen"

import type { RouteGuard } from "./auth-guards"

// Read once, when the router is created. Only the confirmation document
// has the form-action and frame-ancestors policies needed for consent.
export const isConsentDocument =
  typeof window !== "undefined" &&
  window.location.pathname === "/device/authorize"

// The client binds a random IPv4 or IPv6 loopback port. Match its literal
// callback, without URL normalization, credentials, query parameters or
// fragments. The server repeats all checks on the form submission.
export function parseDeviceRequest(
  query: SearchParams,
): Omit<AuthorizeDeviceRequest, "userId" | "locale" | "decision"> | null {
  const { redirect_uri, state, code_challenge, code_challenge_method, scope } =
    query
  if (
    typeof redirect_uri !== "string" ||
    typeof state !== "string" ||
    code_challenge_method !== "S256" ||
    typeof code_challenge !== "string" ||
    !/^[a-zA-Z0-9_-]{1,128}$/.test(state) ||
    !/^[a-zA-Z0-9_-]{43}$/.test(code_challenge)
  )
    return null
  if (scope !== undefined && scope !== "full" && scope !== "upload_draft")
    return null
  const port =
    /^http:\/\/(?:127\.0\.0\.1|\[::1\]):([1-9]\d{3,4})\/callback$/.exec(
      redirect_uri,
    )?.[1]
  if (!port || Number(port) < 1024 || Number(port) > 65535) return null
  const base: Omit<AuthorizeDeviceRequest, "userId" | "locale" | "decision"> = {
    redirect_uri,
    state,
    code_challenge,
    code_challenge_method,
  }
  return scope === "upload_draft" ? { ...base, scope } : base
}

export function deviceRequestSearch(
  params: Omit<AuthorizeDeviceRequest, "userId" | "locale" | "decision">,
): URLSearchParams {
  const search = new URLSearchParams({
    redirect_uri: params.redirect_uri,
    state: params.state,
    code_challenge: params.code_challenge,
    code_challenge_method: params.code_challenge_method,
  })
  if (params.scope === "upload_draft") search.set("scope", params.scope)
  return search
}

/** Preserve just the handoff through passkey, OIDC and account linking. */
export const requireDeviceSignIn: RouteGuard = ({ session, query }) => {
  if (session) return null
  const request = parseDeviceRequest(query)
  if (!request) return null
  const target = "/device/authorize?" + deviceRequestSearch(request)
  return "/login?" + new URLSearchParams({ redirect: target })
}
