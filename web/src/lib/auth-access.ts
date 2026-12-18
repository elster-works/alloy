import type { Permission, PublicAuthConfig } from "@/api/schema.gen"

import { hasPermissionInList } from "./permissions"
import { currentSession, type Session } from "./session"

/** An active account without permissions can still manage its sign-in. */
export function hasNoAccess(): boolean {
  const user = currentSession()?.user
  return user?.status === "active" && user.permissions.length === 0
}

/**
 * Whether the session holds `permission`. Without a session argument it reads
 * the current session, so calls inside JSX or memos are reactive.
 */
export function hasPermission(
  permission: Permission,
  session: Session | null = currentSession(),
): boolean {
  return hasPermissionInList(session?.user.permissions, permission)
}

/** Whether the session holds at least one of `permissions`. */
export function hasAnyPermission(
  permissions: readonly Permission[],
  session: Session | null = currentSession(),
): boolean {
  return permissions.some((permission) => hasPermission(permission, session))
}

/**
 * Whether the session's user has full admin permissions (instance + users).
 */
export function isAdmin(session: Session | null = currentSession()): boolean {
  return (
    hasPermission("instance:manage", session) &&
    hasPermission("users:manage", session)
  )
}

/** Whether the first SSO sign-in of an unlinked identity creates an account. */
export function canOidcSignUp(config: PublicAuthConfig): boolean {
  return config.oidc?.allowSignUp === true
}

/**
 * Whether the dedicated `/sign-up` page is open. Only passkey registration
 * needs its own form; single sign-on creates accounts directly from `/login`.
 */
export function canSignUp(config: PublicAuthConfig): boolean {
  return config.openRegistrations && config.passkeyEnabled
}
