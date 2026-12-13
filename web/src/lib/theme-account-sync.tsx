import { createEffect, createMemo } from "solid-js"

import { api } from "@/api/client"
import type { ThemePreferences } from "@/api/schema.gen"
import {
  applySyncedThemePreferences,
  getThemeState,
  subscribeThemeEdits,
  syncedThemePreferences,
} from "@/ui/lib/theme"

import { loadAccountThemes } from "./account-themes"
import { clientLogger } from "./client-log"
import { currentUser, setCurrentUser, recheckSession } from "./session"

/** Coalesces bursts, such as clicking through themes, into one save. */
const SAVE_DELAY_MS = 800
/**
 * Another device's change arrives with the next session and theme list read;
 * coming back to the tab reads them again, at most this often.
 */
const REVALIDATE_INTERVAL_MS = 30_000

const THEME_MODES = new Set(["system", "light", "dark"])
// `ThemeVariantId` in api/openapi.yaml.
const THEME_VARIANT_ID = /^[a-z0-9][a-z0-9:-]{0,79}$/

/**
 * Local storage is not validated against the contract; ids that don't fit
 * stay local instead of failing the save.
 */
function isSyncable(value: ThemePreferences): boolean {
  return (
    THEME_MODES.has(value.mode) &&
    THEME_VARIANT_ID.test(value.light) &&
    THEME_VARIANT_ID.test(value.dark)
  )
}

let saveTimer: number | undefined
let saving: Promise<void> | null = null
let queued: ThemePreferences | null = null

function scheduleSave(synced: ThemePreferences) {
  queued = synced
  window.clearTimeout(saveTimer)
  saveTimer = window.setTimeout(() => {
    saveTimer = undefined
    void flushSave()
  }, SAVE_DELAY_MS)
}

/** Saves the latest queued theme, one request at a time. */
async function flushSave(): Promise<void> {
  if (saving) await saving
  const next = queued
  queued = null
  if (!next || !isSyncable(next)) return
  const request = api
    .updateMyThemePreferences({ body: next })
    .then((user) => setCurrentUser(user))
    .catch((cause: unknown) =>
      clientLogger.warn("[theme] Couldn't save theme.", cause),
    )
    .finally(() => {
      if (saving === request) saving = null
    })
  saving = request
  await request
}

function saveOutstanding(): boolean {
  return saveTimer !== undefined || saving !== null || queued !== null
}

/**
 * Shares the theme between the signed-in user's devices: edits made here are
 * saved to the account, and the account's theme is adopted when the session
 * loads. Devices with sync off (see the Appearance settings) do neither, but
 * still get the account's custom themes. Rendered once, in the root layout.
 */
export function ThemeAccountSync() {
  const userId = createMemo(() => currentUser()?.id ?? null)
  // Compared by content, so the effect below re-runs only when the saved
  // theme changes, not on every new session object.
  const saved = createMemo(() => currentUser()?.themePreferences ?? null, {
    equals: (a, b) => JSON.stringify(a) === JSON.stringify(b),
  })

  createEffect(userId, (id) => {
    if (!id) return
    void loadAccountThemes()
    const unsubscribe = subscribeThemeEdits(scheduleSave)
    return () => {
      unsubscribe()
      window.clearTimeout(saveTimer)
      saveTimer = undefined
      queued = null
      saving = null
    }
  })

  createEffect(
    () => [userId(), saved()] as const,
    ([id, preferences]) => {
      // An edit still on its way would be undone by the older saved copy; the
      // save's response brings the session up to date afterwards.
      if (!id || saveOutstanding()) return
      if (preferences) {
        applySyncedThemePreferences(preferences)
        return
      }
      // The account has no theme yet, so this device's becomes it.
      const local = getThemeState().preferences
      if (local.sync) scheduleSave(syncedThemePreferences(local))
    },
  )

  createEffect(userId, (id) => {
    if (!id) return
    let lastRead = Date.now()
    const revalidate = () => {
      if (document.visibilityState !== "visible") return
      if (Date.now() - lastRead < REVALIDATE_INTERVAL_MS) return
      lastRead = Date.now()
      recheckSession()
      void loadAccountThemes()
    }
    document.addEventListener("visibilitychange", revalidate)
    return () => document.removeEventListener("visibilitychange", revalidate)
  })

  return null
}
