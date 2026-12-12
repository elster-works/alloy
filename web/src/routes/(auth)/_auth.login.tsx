import { useNavigate, type SearchParams } from "@solidjs/router"
import { createEffect, createMemo, createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { PublicOidcConfig } from "@/api/schema.gen"
import { DesktopReconnect } from "@/components/desktop/reconnect"
import { LoginPageInner } from "@/components/routes/login/login-page-inner"
import {
  OAuthLinkPage,
  type PendingLink,
} from "@/components/routes/login/oauth-link-page"
import { clientLogger } from "@/lib/client-log"
import { OAUTH_LINK_QUERY_KEY } from "@/lib/contracts"
import { desktopBridge } from "@/lib/desktop/bridge"
import { sanitizeLoginRedirect } from "@/lib/login-redirect"
import { publicConfig } from "@/lib/public-config"
import { searchFlag, useRouteSearch } from "@/lib/route-search"
import { currentSession } from "@/lib/session"

interface LoginSearch {
  /** Same-origin path to continue to after signing in. */
  redirect?: string
  /** A sign-in found the account disabled: offer reactivation. */
  reactivate?: true
  /** The OIDC callback kept a sign-in to link (`?link=true`). */
  link?: true
}

function parseLoginSearch(search: SearchParams): LoginSearch {
  const result: LoginSearch = {}
  const target = sanitizeLoginRedirect(search.redirect)
  if (target) result.redirect = target
  if (searchFlag(search.reactivate)) result.reactivate = true
  if (searchFlag(search[OAUTH_LINK_QUERY_KEY])) result.link = true
  return result
}

/**
 * The OIDC sign-in this browser holds for linking, if any. The callback adds
 * the link flag when it keeps one, but only the server knows whether it
 * exists, so a crafted link URL shows the normal login page.
 */
async function loadPendingLink(
  provider: PublicOidcConfig,
): Promise<PendingLink | null> {
  try {
    const data = await api.getPendingOAuthLink()
    return data ? { provider, accountLabel: data.accountLabel } : null
  } catch (cause) {
    clientLogger.warn("[auth] Pending OAuth link lookup failed.", cause)
    return null
  }
}

/**
 * `/login` (guard: `redirectSignedInUnlessLinking`): the sign-in methods, or
 * the OAuth link step while the server holds a pending link for this
 * browser. A signed-in visitor confirms the link here; without one they go
 * on to the redirect target.
 */
export default function LoginPage() {
  const host = desktopBridge()
  if (typeof host?.openConnect === "function")
    return <DesktopReconnect host={host} />
  const search = useRouteSearch(parseLoginSearch)
  const navigate = useNavigate()
  const [checks, setChecks] = createSignal(0)

  const pendingLink = createMemo(() => {
    checks()
    const oidc = publicConfig().oidc
    if (!search().link || !oidc) return null
    return loadPendingLink(oidc)
  })

  // The guard lets a signed-in visitor through while `?link=true`; with no
  // link to confirm they move on as on any other sign-in page.
  const leave = createMemo(() =>
    search().link === true &&
    currentSession() !== null &&
    pendingLink() === null
      ? (search().redirect ?? "/")
      : null,
  )
  createEffect(leave, (target) => {
    if (target) navigate(target, { replace: true })
  })

  return (
    <Show
      when={pendingLink()}
      fallback={
        <Show when={leave() === null}>
          <LoginPageInner
            config={publicConfig()}
            redirectTo={search().redirect}
            reactivate={search().reactivate === true}
          />
        </Show>
      }
    >
      {(link) => (
        <OAuthLinkPage
          config={publicConfig()}
          link={link()}
          redirectTo={search().redirect}
          onStale={() => setChecks((count) => count + 1)}
        />
      )}
    </Show>
  )
}
