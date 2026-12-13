import { createSignal, flush } from "solid-js"

import { api, onUnauthorized } from "@/api/client"
import type { AuthUser, Session } from "@/api/schema.gen"

import { clientLogger } from "./client-log"
import { desktopWindow } from "./desktop"
import { resetClientState } from "./query-client"

export type { Session }

/**
 * The signed-in session, or null. Like the public config it is loaded before
 * the first render (`main.tsx`), so reads never wait: route guards and
 * components treat it as a plain reactive value.
 *
 * Writers: `loadSession` (boot, re-checks), the sign-in flows in
 * `auth-client.ts` (`setSession` with the session a sign-in returns), and
 * `auth-flow.ts` on sign-out. Every write re-runs the route guard, so a
 * signed-out visitor on a protected page goes to /login on their own.
 */
const [session, setSessionSignal] = createSignal<Session | null>(null)

/** The current session, or null when signed out. */
export function currentSession(): Session | null {
  return session()
}

/** The signed-in user, or null when signed out. */
export function currentUser(): AuthUser | null {
  return session()?.user ?? null
}

/** Replaces the session, e.g. with the one a sign-in answered. */
export function setSession(next: Session | null): void {
  // Invalidate any read started before this sign-in, sign-out or profile edit.
  pending = null
  const previous = session()?.user.id
  setSessionSignal(next)
  // Callers navigate right after a sign-in or sign-out; the guards and the
  // next page must already see the new value.
  flush()
  if (previous && previous !== next?.user.id) resetClientState()
}

/**
 * Updates the signed-in user in place, after a write that answers with the
 * new user (`updateMe`, avatar uploads, theme preferences).
 */
export function setCurrentUser(user: AuthUser): void {
  const current = session()
  if (!current || current.user.id !== user.id) return
  setSession({ ...current, user })
}

/**
 * The server sets this non-HttpOnly cookie beside the session cookie, so page
 * code can tell whether a session probably exists without a request. The
 * desktop host installs only the HttpOnly cookie after browser sign-in.
 */
function hasSessionCookie(): boolean {
  return document.cookie
    .split(";")
    .some((part) => part.trim() === "alloy_is_authenticated=true")
}

let pending: Promise<Session | null> | null = null

/**
 * Reads the session from the server and stores it. Concurrent callers share
 * one request. A failed read keeps the current state (at boot: signed out)
 * instead of blocking the app.
 */
export function loadSession(): Promise<Session | null> {
  if (pending) return pending
  const request = readSession().then((fresh) => {
    if (pending !== request) return session()
    pending = null
    if (fresh !== undefined) setSession(fresh)
    return session()
  })
  pending = request
  return request
}

export function recheckSession(): void {
  if (currentSession()) void loadSession()
}

export function installSessionRecheck(): void {
  // Avoid tracking the session inside the query that received the 401.
  onUnauthorized(() => queueMicrotask(recheckSession))
}

let loadWarningLogged = false

/** The server's answer, or undefined when it couldn't be asked. */
async function readSession(): Promise<Session | null | undefined> {
  if (!hasSessionCookie() && !desktopWindow) return null
  try {
    return await api.getSession()
  } catch (cause) {
    if (!loadWarningLogged) {
      loadWarningLogged = true
      clientLogger.warn("[auth] Failed to refresh session.", cause)
    }
    return undefined
  }
}
