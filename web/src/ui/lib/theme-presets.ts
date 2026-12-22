import type { ThemeAppearance, ThemeColors } from "@/ui/lib/theme-colors"

import type { CustomTheme } from "./theme-custom"
import { DARK_THEME_VARIANTS } from "./theme-presets-dark"
import { LIGHT_THEME_VARIANTS } from "./theme-presets-light"

/**
 * Bundled themes. A theme groups the variants that belong together — a light
 * and one or more dark palettes — and each appearance picks one variant on
 * its own, so light can come from one theme and dark from another.
 */

export interface ThemeVariant {
  id: string
  /** Base theme names are marked for translation; palette names are proper nouns. */
  label: string
  appearance: ThemeAppearance
  colors: ThemeColors
}

export interface ThemeFamily {
  id: string
  label: string
  /** The first variant of each appearance is the one a whole-theme pick uses. */
  variants: readonly ThemeVariant[]
  /** The saved theme behind this family, or null for a bundled one. */
  custom: CustomTheme | null
}

const FUNKBILD_THEME_ID = "funkbild"

export const DEFAULT_THEME_VARIANT_IDS = {
  light: "funkbild-light",
  dark: "funkbild-dark",
} as const satisfies Record<ThemeAppearance, string>

const PRESET_VARIANTS = [...LIGHT_THEME_VARIANTS, ...DARK_THEME_VARIANTS]

/** Funkbild's own light and dark, which each appearance falls back to. */
export const DEFAULT_THEME_VARIANTS = {
  light: presetVariant(DEFAULT_THEME_VARIANT_IDS.light),
  dark: presetVariant(DEFAULT_THEME_VARIANT_IDS.dark),
} as const satisfies Record<ThemeAppearance, ThemeVariant>

export const BUILTIN_THEMES: readonly ThemeFamily[] = [
  builtinTheme(FUNKBILD_THEME_ID, "Funkbild", [
    "funkbild-light",
    "funkbild-dark",
  ]),
  builtinTheme("catppuccin", "Catppuccin", [
    "catppuccin-latte",
    "catppuccin-frappe",
    "catppuccin-macchiato",
    "catppuccin-mocha",
  ]),
  builtinTheme("nord", "Nord", ["nord-light", "nord"]),
  builtinTheme("one", "One", ["one-light", "one-dark"]),
  builtinTheme("rose-pine", "Rosé Pine", [
    "rose-pine-dawn",
    "rose-pine",
    "rose-pine-moon",
  ]),
  builtinTheme("gruvbox", "Gruvbox", ["gruvbox-light", "gruvbox-dark"]),
]

/** The two default Funkbild variants. */
export function isFunkbildThemeVariant(id: string): boolean {
  return (
    id === DEFAULT_THEME_VARIANT_IDS.light ||
    id === DEFAULT_THEME_VARIANT_IDS.dark
  )
}

/** The variant a whole-theme pick assigns to `appearance`, if it has one. */
export function themeFamilyDefault(
  family: ThemeFamily,
  appearance: ThemeAppearance,
): ThemeVariant | undefined {
  return family.variants.find((variant) => variant.appearance === appearance)
}

function builtinTheme(
  id: string,
  label: string,
  variantIds: readonly string[],
): ThemeFamily {
  return {
    id,
    label,
    variants: variantIds.map(presetVariant),
    custom: null,
  }
}

function presetVariant(id: string): ThemeVariant {
  const variant = PRESET_VARIANTS.find((candidate) => candidate.id === id)
  if (!variant) throw new Error(`Unknown theme preset: ${id}`)
  return variant
}
