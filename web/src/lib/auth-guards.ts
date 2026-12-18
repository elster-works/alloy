import type { SearchParams } from "@solidjs/router"

import type { PublicAuthConfig } from "@/api/schema.gen"

import { canSignUp, hasPermission } from "./auth-access"
import { sanitizeLoginRedirect } from "./login-redirect"
import type { Session } from "./session"

/**
 * Route guards: pure functions from the auth state and the location to a
 * redirect target, or null to let the route render.
 *
 * Routes declare theirs in `router.tsx` as `info: { guard }`. `<RouteGuard>`
 * (src/routes/route-guard.tsx) runs `redirectToSetup` and then every matched
 * route's guard, outermost first; the first target wins. It renders nothing
 * of the page while a guard redirects, and it re-runs whenever the session,
 * the config or the location changes, so signing out on a protected page
 * moves it to /login without a reload.
 */
interface GuardContext {
  session: Session | null
  config: PublicAuthConfig
  pathname: string
  query: SearchParams
}

export type RouteGuard = (context: GuardContext) => string | null

declare module "@solidjs/router" {
  interface RouteInfo {
    /** Redirect target, or null to render. See `@/lib/auth-guards`. */
    guard?: RouteGuard
  }
}

/** Runs guards in order; the first redirect wins. */
export function allGuards(...guards: RouteGuard[]): RouteGuard {
  return (context) => {
    for (const guard of guards) {
      const target = guard(context)
      if (target !== null) return target
    }
    return null
  }
}

/**
 * Root guard, applied to every route: a server without an admin sends every
 * page to `/setup`.
 */
export const redirectToSetup: RouteGuard = ({ config, pathname }) =>
  config.setupRequired && pathname !== "/setup" ? "/setup" : null

/** `/setup` only exists while setup is pending. */
export const requireSetupPending: RouteGuard = ({ config }) =>
  config.setupRequired ? null : "/"

/** Pages for a signed-in user: the library, settings, the recovery key. */
export const requireSignedIn: RouteGuard = ({ session }) =>
  session ? null : "/login"

/** The library lists the user's own clips, which takes `clips:read`. */
export const requireLibrary: RouteGuard = ({ session }) =>
  !session ? "/login" : hasPermission("clips:read", session) ? null : "/"

/**
 * Pages for a signed-out visitor (login, sign-up, recover). Already signed
 * in: honor a same-origin `?redirect=` target before falling back to home.
 */
export const redirectSignedIn: RouteGuard = ({ session, query }) =>
  session ? (sanitizeLoginRedirect(query.redirect) ?? "/") : null

/**
 * Set while /recover shows the key a recovery just made. The recovery signs
 * the visitor in, which re-runs the guards, and `redirectSignedIn` would send
 * them home before they saved the new key. Set before the recovery starts
 * (the session lands inside it), cleared when the page is left.
 */
let showingRecoveredKey = false

export function setShowingRecoveredKey(showing: boolean): void {
  showingRecoveredKey = showing
}

/** The recover page's guard: `redirectSignedIn`, except as above. */
export const redirectSignedInUnlessShowingRecoveredKey: RouteGuard = (
  context,
) => (showingRecoveredKey ? null : redirectSignedIn(context))

/** Sign-up is open only while passkey registration is enabled. */
export const requireSignUpOpen: RouteGuard = ({ config }) =>
  canSignUp(config) ? null : "/login"

/** Passkey-only pages (recover, recovery key) on a passkey-less instance. */
export function requirePasskeys(fallback: string): RouteGuard {
  return ({ config }) => (config.passkeyEnabled ? null : fallback)
}

/** A shared clip's permalink, which the server lets through its gate. */
const CLIP_PERMALINK = /^\/games\/[^/]+\/clips\/[^/]+\/?$/

/**
 * The client side of the "require sign-in to browse" gate. The server
 * already answers a document request for any other page with a redirect to
 * /login (web-serving.md, section 4); this covers navigation inside the app
 * and a session that ends while a page is open. A clip permalink stays
 * reachable, as on the server: the API decides whether its clip is public.
 */
export const browseGate: RouteGuard = ({ config, session, pathname }) => {
  if (session?.user.status === "active") return null
  if (!config.requireAuthToBrowse) return null
  return CLIP_PERMALINK.test(pathname) ? null : "/login"
}

/**
 * The login page's guard: like `redirectSignedIn`, except while the OIDC
 * callback asks to link a kept sign-in (`?link=true`), which a signed-in
 * user confirms on this page. The page itself checks with the server that
 * the link exists.
 */
export const redirectSignedInUnlessLinking: RouteGuard = (context) => {
  return context.query.link === "true" ? null : redirectSignedIn(context)
}
