import { createSignal, flush } from "solid-js"

import { api } from "@/api/client"
import type { PublicAuthConfig } from "@/api/schema.gen"

import { clientLogger } from "./client-log"

/**
 * The instance's public sign-in configuration (`PublicAuthConfig`): whether
 * setup is pending, which sign-up and sign-in methods are open, the browse
 * gate and the login splash.
 *
 * Loaded once before the first render (`main.tsx` awaits `loadPublicConfig`),
 * so every reader can treat it as present. The server inlines it into the
 * page as `globalThis.__FUNKBILD_PUBLIC_CONFIG__` (api/web-serving.md, section
 * 4); it is read once and deleted, and fetched from `getPublicAuthConfig`
 * when absent (the Vite dev server serves a plain index.html).
 */
const [config, setConfig] = createSignal<PublicAuthConfig | null>(null)

let loading: Promise<PublicAuthConfig> | null = null

/** The config. Reactive: re-reads after `reloadPublicConfig`. */
export function publicConfig(): PublicAuthConfig {
  const value = config()
  if (!value) throw new Error("publicConfig() was read before boot loaded it")
  return value
}

/** Loads the config once; later calls share the first load. */
export function loadPublicConfig(): Promise<PublicAuthConfig> {
  loading ??= (async () => {
    const value = takeBootConfig() ?? (await fetchPublicConfig())
    applyPublicConfig(value)
    return value
  })().catch((cause: unknown) => {
    loading = null
    throw cause
  })
  return loading
}

/**
 * Fetches the config again: after an admin edits it, after setup or a
 * sign-up changes `setupRequired`, and when client state is reset. Readers
 * keep the current value until the new one lands.
 */
export function reloadPublicConfig(): Promise<PublicAuthConfig> {
  loading = null
  return loadPublicConfig()
}

function applyPublicConfig(value: PublicAuthConfig): void {
  setConfig(value)
  // Boot renders right after the load resolves; make the value readable now
  // rather than after the next microtask.
  flush()
}

interface BootConfigHolder {
  __FUNKBILD_PUBLIC_CONFIG__?: PublicAuthConfig
}

function takeBootConfig(): PublicAuthConfig | null {
  // SAFETY: the server writes this optional global from PublicAuthConfig
  // (web-serving.md, section 4); nothing else sets it.
  const holder = globalThis as BootConfigHolder
  const value = holder.__FUNKBILD_PUBLIC_CONFIG__
  if (!value) return null
  // Consumed once: a later reload must ask the server, not reuse the
  // snapshot the page was served with.
  delete holder.__FUNKBILD_PUBLIC_CONFIG__
  return value
}

async function fetchPublicConfig(): Promise<PublicAuthConfig> {
  try {
    return await api.getPublicAuthConfig()
  } catch (cause) {
    if (import.meta.env.DEV) {
      // DEV ONLY, never in a build (Vite folds `import.meta.env.DEV` to
      // false and drops this branch): with no API server running, boot on a
      // fixed signed-out config so the shell and screens can still be worked
      // on. Every other request still fails visibly.
      clientLogger.warn(
        "[dev] Couldn't load the public auth config; using the dev fallback.",
        cause,
      )
      return {
        setupRequired: false,
        openRegistrations: true,
        passkeyEnabled: true,
        requireAuthToBrowse: false,
        oidc: null,
        loginSplash: { enabled: false, blurPx: 0, darkenOpacity: 0 },
      }
    }
    throw cause
  }
}
