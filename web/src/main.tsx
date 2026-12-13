import { render } from "@solidjs/web"

import { RouteErrorState } from "@/components/feedback/route-state"

import "@/ui/styles/globals.css"
import { initializeClientLocale } from "@/i18n"
import { removeBootSplash } from "@/lib/boot-splash"
import { installDeploymentRecovery } from "@/lib/deployment-recovery"
import { loadPublicConfig } from "@/lib/public-config"
import { installSessionRecheck, loadSession } from "@/lib/session"
import { initTheme } from "@/ui/lib/theme"

import { Router } from "./router"
import { RootLayout } from "./routes/__root"

const root = document.getElementById("root")
if (!root) throw new Error("Missing root element")
const mount = root

installDeploymentRecovery()
initializeClientLocale()
initTheme()

// A 401 while signed in re-checks the session; once the server no longer
// knows it, the session is cleared (which sends protected pages to /login
// through the route guard) and the previous viewer's data is dropped.
installSessionRecheck()

async function boot() {
  try {
    // Both are needed by every route guard, so the app renders once they are
    // in; the boot splash covers the wait.
    await Promise.all([loadPublicConfig(), loadSession()])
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
