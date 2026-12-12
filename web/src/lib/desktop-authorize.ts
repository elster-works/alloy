import type { SearchParams } from "@solidjs/router"

import type { AuthorizeDesktopRequest } from "@/api/schema.gen"

import type { RouteGuard } from "./auth-guards"

// Read once, when the router is created. Only the confirmation document
// has the form-action and frame-ancestors policies needed for consent.
export const isConsentDocument =
  typeof window !== "undefined" &&
  window.location.pathname === "/desktop/authorize"

// The host binds a random IPv4 loopback port. Match its literal callback,
// without URL normalization, credentials, query parameters or fragments.
// The server repeats all checks on the form submission.
export function parseDesktopRequest(
  query: SearchParams,
): Omit<AuthorizeDesktopRequest, "userId" | "locale" | "decision"> | null {
  const { redirect_uri, state, code_challenge, code_challenge_method } = query
  if (
    typeof redirect_uri !== "string" ||
    typeof state !== "string" ||
    code_challenge_method !== "S256" ||
    typeof code_challenge !== "string" ||
    !/^[a-zA-Z0-9_-]{1,128}$/.test(state) ||
    !/^[a-zA-Z0-9_-]{43}$/.test(code_challenge)
  )
    return null
  const port = /^http:\/\/127\.0\.0\.1:([1-9]\d{3,4})\/callback$/.exec(
    redirect_uri,
  )?.[1]
  if (!port || Number(port) < 1024 || Number(port) > 65535) return null
  return { redirect_uri, state, code_challenge, code_challenge_method }
}

/** Preserve just the handoff through passkey, OIDC and account linking. */
export const requireDesktopSignIn: RouteGuard = ({ session, query }) => {
  if (session) return null
  const request = parseDesktopRequest(query)
  if (!request) return null
  const target = "/desktop/authorize?" + new URLSearchParams(request)
  return "/login?" + new URLSearchParams({ redirect: target })
}
