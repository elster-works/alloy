import type { SearchParams } from "@solidjs/router"

import type { Permission } from "@/api/schema.gen"

import type { RouteGuard } from "./auth-guards"
import { canonicalPermissions, isPermission } from "./permissions"

// Read once, when the router is created. Only the confirmation document
// has the form-action and frame-ancestors policies needed for consent.
export const isConsentDocument =
  typeof window !== "undefined" &&
  window.location.pathname === "/device/authorize"

export interface ParsedDeviceRequest {
  redirect_uri: string
  state: string
  code_challenge: string
  code_challenge_method: "S256"
  scope: string
  permissions: Permission[]
  device_name?: string
}

function parseScope(raw: string): Permission[] | null {
  if (raw.length === 0 || raw.length > 512) return null
  const fields = raw.trim().split(/\s+/).filter(Boolean)
  if (fields.length === 0) return null
  const valid: Permission[] = []
  for (const field of fields) {
    if (!isPermission(field)) return null
    valid.push(field)
  }
  return canonicalPermissions(valid)
}

// The client binds a random IPv4 or IPv6 loopback port. Match its literal
// callback, without URL normalization, credentials, query parameters or
// fragments. The server repeats all checks on the form submission.
export function parseDeviceRequest(
  query: SearchParams,
): ParsedDeviceRequest | null {
  const {
    redirect_uri,
    state,
    code_challenge,
    code_challenge_method,
    scope,
    device_name,
  } = query
  if (
    typeof redirect_uri !== "string" ||
    typeof state !== "string" ||
    typeof scope !== "string" ||
    code_challenge_method !== "S256" ||
    typeof code_challenge !== "string" ||
    !/^[a-zA-Z0-9_-]{1,128}$/.test(state) ||
    !/^[a-zA-Z0-9_-]{43}$/.test(code_challenge)
  )
    return null
  if (
    device_name !== undefined &&
    (typeof device_name !== "string" || device_name.length > 256)
  )
    return null
  const permissions = parseScope(scope)
  if (!permissions || permissions.length === 0) return null
  const port =
    /^http:\/\/(?:127\.0\.0\.1|\[::1\]):([1-9]\d{3,4})\/callback$/.exec(
      redirect_uri,
    )?.[1]
  if (!port || Number(port) < 1024 || Number(port) > 65535) return null
  const normalizedScope = permissions.join(" ")
  const trimmedName = device_name?.trim()
  const parsed: ParsedDeviceRequest = {
    redirect_uri,
    state,
    code_challenge,
    code_challenge_method,
    scope: normalizedScope,
    permissions,
  }
  if (trimmedName) parsed.device_name = trimmedName
  return parsed
}

export function deviceRequestSearch(
  params: ParsedDeviceRequest,
): URLSearchParams {
  const search = new URLSearchParams({
    redirect_uri: params.redirect_uri,
    state: params.state,
    code_challenge: params.code_challenge,
    code_challenge_method: params.code_challenge_method,
    scope: params.scope,
  })
  if (params.device_name) search.set("device_name", params.device_name)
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
