import { render } from "@solidjs/web"

import { RouteErrorState } from "@/components/feedback/route-state"

import "@/ui/styles/globals.css"
import { initializeClientLocale } from "@/i18n"
import { removeBootSplash } from "@/lib/boot-splash"
import { installDeploymentRecovery } from "@/lib/deployment-recovery"
import { loadPublicConfig } from "@/lib/public-config"
import { installSessionRecheck, loadSession } from "@/lib/session"
import { initTheme } from "@/ui/lib/theme"

import { preloadRouteCode, Router } from "./router"
import { RootLayout } from "./routes/__root"

const root = document.getElementById("root")
if (!root) throw new Error("Missing root element")
const mount = root

installDeploymentRecovery()
const localeReady = initializeClientLocale()
initTheme()

// A 401 while signed in re-checks the session; once the server no longer
// knows it, the session is cleared (which sends protected pages to /login
// through the route guard) and the previous viewer's data is dropped.
installSessionRecheck()

async function boot() {
  preloadRouteCode(window.location.pathname)
  try {
    // Locale catalog (no-op for en), public config, and session run in parallel
    // so the boot splash covers all three without serialising them.
    await Promise.all([localeReady, loadPublicConfig(), loadSession()])
  } catch (cause) {
    render(
      () => (
        <RouteErrorState
          error={cause}
          reset={() => window.location.reload()}
          variant="screen"
        />
      ),
      mount,
    )
    removeBootSplash()
    return
  }

  render(
    () => (
      <Router>{(props) => <RootLayout>{props.children}</RootLayout>}</Router>
    ),
    mount,
  )
}

void boot()
