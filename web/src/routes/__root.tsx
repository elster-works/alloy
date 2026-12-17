import type { JSX } from "@solidjs/web"
import { Errored, lazy, Loading, onSettled, Show } from "solid-js"

import { OAuthErrorToast } from "@/components/auth/oauth-error-toast"
import { removeBootSplash } from "@/lib/boot-splash"
import { currentUser } from "@/lib/session"
import { ThemeAccountSync } from "@/lib/theme-account-sync"
import { Toaster } from "@/ui/components/toaster"

import { RouteBoundary } from "./route-boundary"
import { RouteGuard } from "./route-guard"

// Only a session on a disabled account sees it, so it loads when one does.
const ReactivateAccountPrompt = lazy(
  () => import("@/components/auth/reactivate-account-prompt"),
  { export: "ReactivateAccountPrompt" },
)

/**
 * The root layout: always mounted, around every route. It owns the app-wide
 * pieces (theme sync, root overlays, the one toast portal), the last-resort
 * error screen, the route guard, and the end of the boot splash.
 */
export function RootLayout(props: { children?: JSX.Element }) {
  return (
    <>
      <RouteBoundary variant="screen">
        {/* No fallback: until the first route is ready the boot splash is
            still up, and after that navigations keep the old page on screen
            until the next one can render. */}
        <Loading>
          <RouteGuard>
            {props.children}
            <BootSplashDone />
          </RouteGuard>
        </Loading>
      </RouteBoundary>
      <ThemeAccountSync />
      <OAuthErrorToast />
      <Show when={currentUser()?.disabledAt}>
        {/* Outside the route boundary: if its code can't be fetched the
            page stays up, and deployment recovery handles a stale build. */}
        <Errored fallback={null}>
          <Loading fallback={null}>
            <ReactivateAccountPrompt />
          </Loading>
        </Errored>
      </Show>
      {/* Global toast portal, rendered once so every route can call
          `toast.*` without mounting its own. */}
      <Toaster />
    </>
  )
}

/**
 * Mounted beside the first page that passes its guards; settles once that
 * page (its lazy code, and any read it makes outside a `<Loading>` of its
 * own) has rendered.
 */
function BootSplashDone() {
  onSettled(() => removeBootSplash())
  return null
}
