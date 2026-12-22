import { t } from "@/i18n"
import { toast } from "@/ui/lib/toast"

import {
  readSessionStorageItem,
  writeSessionStorageItem,
} from "./browser-storage"
import { clientLogger } from "./client-log"

const RELOADED_ASSET_SIGNATURE_KEY = "funkbild.deployment-recovery-target"
const WEB_BUILD_TOAST_ID = "funkbild-web-build-update"

/** How often a visible tab re-reads the app shell to spot a server redeploy. */
const WEB_BUILD_CHECK_INTERVAL_MS = 15 * 60_000
/**
 * Minimum gap between checks triggered by the tab regaining focus or
 * visibility, so alt-tabbing does not hammer the server.
 */
const WEB_BUILD_FOCUS_CHECK_MIN_GAP_MS = 5 * 60_000

let reloadHolds = 0

/**
 * Keeps a missing chunk from reloading the page while it holds something a
 * reload would lose, such as a file picked for upload. The reload is offered
 * instead. Call the returned function once it is safe again.
 */
export function holdDeploymentReload(): () => void {
  let held = true
  reloadHolds += 1
  return () => {
    if (held) reloadHolds -= 1
    held = false
  }
}

/**
 * A missing chunk can leave the tab unusable after an upgrade. Recover
 * once per build on a preload failure. On a routine check, offer a reload
 * so an edit or upload in progress can finish first.
 */
export function installDeploymentRecovery(): void {
  const loadedAssetSignature = appShellAssetSignature(
    document,
    window.location.href,
  )
  if (!loadedAssetSignature) return

  let checking = false
  const check = (mode: "recover" | "notify") => {
    if (checking) return
    checking = true
    void checkForDeployment(loadedAssetSignature, mode).finally(() => {
      checking = false
    })
  }

  window.addEventListener("vite:preloadError", () => check("recover"))

  let lastCheckedAt = Date.now()
  const poll = () => {
    if (navigator.onLine === false) return
    lastCheckedAt = Date.now()
    check("notify")
  }
  const resume = () => {
    if (Date.now() - lastCheckedAt >= WEB_BUILD_FOCUS_CHECK_MIN_GAP_MS) poll()
  }
  window.setInterval(() => {
    if (document.visibilityState === "visible") poll()
  }, WEB_BUILD_CHECK_INTERVAL_MS)
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") resume()
  })
  window.addEventListener("focus", resume)
}

let notifiedAssetSignature: string | null = null

async function checkForDeployment(
  loadedAssetSignature: string,
  mode: "recover" | "notify",
): Promise<void> {
  // Capture an active reload hold before the async fetch so releasing it
  // while the check is in flight cannot force-reload the page unexpectedly.
  const heldAtStart = reloadHolds > 0
  const latestAssetSignature = await fetchLatestAssetSignature().catch(
    (cause: unknown) => {
      clientLogger.warn(
        "Could not check for an updated Funkbild web build:",
        cause,
      )
      return null
    },
  )

  if (!latestAssetSignature || latestAssetSignature === loadedAssetSignature)
    return

  if (mode === "notify" || heldAtStart || reloadHolds > 0) {
    // One routine notice per build is enough. After a missing chunk only the
    // reload helps, so offer it each time.
    if (mode === "notify" && latestAssetSignature === notifiedAssetSignature)
      return
    notifiedAssetSignature = latestAssetSignature
    showWebBuildUpdateNotice(latestAssetSignature)
  } else if (
    latestAssetSignature !==
      readSessionStorageItem(RELOADED_ASSET_SIGNATURE_KEY) &&
    writeSessionStorageItem(RELOADED_ASSET_SIGNATURE_KEY, latestAssetSignature)
  ) {
    // Without durable per-tab state, a broken build could cause a reload loop.
    window.location.reload()
  }
}

function showWebBuildUpdateNotice(latestAssetSignature: string): void {
  toast.info(t("Funkbild was updated"), {
    id: WEB_BUILD_TOAST_ID,
    description: t(
      "This server now runs a newer version of Funkbild. Reload to use it.",
    ),
    duration: Infinity,
    action: {
      label: t("Reload"),
      onClick: () => {
        // A user-requested reload should always happen, so do not let a
        // remembered recovery target for the same build block it.
        writeSessionStorageItem(
          RELOADED_ASSET_SIGNATURE_KEY,
          latestAssetSignature,
        )
        window.location.reload()
      },
    },
  })
}

async function fetchLatestAssetSignature(): Promise<string | null> {
  const response = await fetch(window.location.href, {
    cache: "no-store",
    credentials: "same-origin",
    headers: { Accept: "text/html" },
  })
  if (!response.ok) return null

  return appShellAssetSignature(
    new DOMParser().parseFromString(await response.text(), "text/html"),
    response.url,
  )
}

function appShellAssetSignature(
  document: Document,
  baseUrl: string,
): string | null {
  const assets = Array.from(
    document.querySelectorAll<HTMLLinkElement | HTMLScriptElement>(
      'script[type="module"][src], link[rel="modulepreload"][href], link[rel="stylesheet"][href]',
    ),
    (element) => {
      const path = element.getAttribute(
        element.tagName === "SCRIPT" ? "src" : "href",
      )
      return path ? new URL(path, baseUrl).href : ""
    },
  ).filter(Boolean)

  return assets.length > 0 ? JSON.stringify(assets.toSorted()) : null
}
