import type { ThemePreferences as SyncedThemePreferences } from "@/api/schema.gen"
import { isObjectRecord, isStringValue, THEME_MODES } from "@/lib/contracts"
import { createLocalStorageDriver } from "@/ui/lib/local-storage"
import { DEFAULT_THEME_VARIANT_IDS } from "@/ui/lib/theme-presets"

/** Keep in sync with the pre-paint script in web/index.html. */
export const THEME_STORAGE_KEY = "funkbild.theme"

/**
 * The synced choice (mode, and a variant id per appearance where unknown ids
 * fall back to Funkbild), plus whether this device shares it with the account.
 */
export interface ThemePreferences extends SyncedThemePreferences {
  /** Device-local: never sent to the account. */
  sync: boolean
}

export const DEFAULT_THEME_PREFERENCES: ThemePreferences = {
  mode: "system",
  light: DEFAULT_THEME_VARIANT_IDS.light,
  dark: DEFAULT_THEME_VARIANT_IDS.dark,
  sync: true,
}

function normalizeThemePreferences(value: unknown): ThemePreferences {
  if (!isObjectRecord(value)) return { ...DEFAULT_THEME_PREFERENCES }

  const mode =
    THEME_MODES.find((candidate) => candidate === value.mode) ??
    DEFAULT_THEME_PREFERENCES.mode
  const sync = value.sync !== false

  return {
    mode,
    light: isStringValue(value.light)
      ? value.light
      : DEFAULT_THEME_PREFERENCES.light,
    dark: isStringValue(value.dark)
      ? value.dark
      : DEFAULT_THEME_PREFERENCES.dark,
    sync,
  }
}

export const themeStorage = createLocalStorageDriver(
  THEME_STORAGE_KEY,
  normalizeThemePreferences,
)
