import type {
  SaveMyThemeRequest as UserThemeInput,
  UserTheme,
  UserThemeColors,
  UserThemeVariant,
} from "@/api/schema.gen"
import { t } from "@/i18n"
import {
  isObjectRecord,
  isStringValue,
  MAX_THEME_VARIANTS,
  MAX_USER_THEMES,
  THEME_NAME_MAX_LENGTH,
  THEME_VARIANT_NAME_MAX_LENGTH,
  HEX_COLOR_RE,
  USER_THEME_ID_RE,
  USER_THEME_VARIANT_ID_RE,
  type ContractJsonValue,
} from "@/lib/contracts"
import { fieldValues } from "@/lib/field-values"
import { codePointLength, truncateCodePoints } from "@/lib/text-length"
import { createLocalStorageDriver } from "@/ui/lib/local-storage"
import {
  canonicalThemeColors,
  completeThemeColors,
  defaultThemeBackground,
  opaqueThemeColor,
  THEME_APPEARANCES,
  THEME_COLOR_ROLES,
  type ThemeAppearance,
  type ThemeColors,
} from "@/ui/lib/theme-colors"
import type { ThemeFamily, ThemeVariant } from "@/ui/lib/theme-presets"

/**
 * User-made themes: saved to the account, and exported and imported as small
 * JSON files. The browser keeps a copy of the account's list so the first
 * frame and the settings page don't wait for the server. Every stored color is
 * a canonical `#rrggbb`, which keeps the CSS written from them free of
 * anything but colors.
 */

export const CUSTOM_THEMES_STORAGE_KEY = "funkbild.themes"
const THEME_FILE_VERSION = 2
const THEME_SOURCE_MAX_BYTES = 256 * 1024

/** Variant ids are local to each theme. A null name uses the appearance. */
export type CustomThemeVariant = Omit<UserThemeVariant, "colors"> & {
  colors: ThemeColors
}

interface ThemeDraft {
  name: string
  /** At least one, in the order the theme's card shows them. */
  variants: CustomThemeVariant[]
}

export interface CustomTheme extends ThemeDraft {
  id: string
  /** Saved from the guided editor, which only asks for background and accent. */
  guided: boolean
}

interface ThemeSource {
  text: string
  /** File name for errors, or null for pasted JSON. */
  name: string | null
}

interface ThemeImport {
  themes: ThemeDraft[]
  errors: string[]
}

export const customThemeStorage = createLocalStorageDriver<
  readonly CustomTheme[]
>(CUSTOM_THEMES_STORAGE_KEY, normalizeCustomThemes)

/** The account's copy of a theme, with any roles it predates derived. */
export function customThemeFromAccount(theme: UserTheme): CustomTheme {
  return {
    id: theme.id,
    name: theme.name,
    variants: theme.variants.map((variant) => ({
      id: variant.id,
      name: variant.name,
      appearance: variant.appearance,
      colors: completeThemeColors(variant.appearance, variant.colors),
    })),
    guided: theme.guided,
  }
}

export function accountThemeInput(theme: CustomTheme): UserThemeInput {
  return {
    name: theme.name,
    variants: theme.variants.map((variant) => ({
      id: variant.id,
      name: variant.name,
      appearance: variant.appearance,
      colors: canonicalThemeColors(variant.colors),
    })),
    guided: theme.guided,
  }
}

export function newCustomThemeId(): string {
  return `custom-${randomHex(6)}`
}

/** A variant id that none of `taken` has yet. */
export function newThemeVariantId(
  taken: readonly CustomThemeVariant[] = [],
): string {
  for (;;) {
    const id = randomHex(4)
    if (!taken.some((variant) => variant.id === id)) return id
  }
}

/**
 * The variant's name, or its appearance when it has none. Unnamed variants
 * of the same appearance are numbered from the second on: "Dark", "Dark 2".
 */
export function customVariantLabel(
  variants: readonly CustomThemeVariant[],
  variant: CustomThemeVariant,
): string {
  const name = variant.name?.trim()
  if (name) return name
  const appearance = variant.appearance === "light" ? t("Light") : t("Dark")
  const number =
    variants
      .filter(
        (candidate) =>
          !candidate.name?.trim() &&
          candidate.appearance === variant.appearance,
      )
      .findIndex((candidate) => candidate.id === variant.id) + 1
  return number > 1
    ? t("{appearance} {number}", { appearance, number })
    : appearance
}

export function customThemeFamily(theme: CustomTheme): ThemeFamily {
  return {
    id: theme.id,
    label: theme.name,
    variants: theme.variants.map((variant): ThemeVariant => ({
      id: `${theme.id}:${variant.id}`,
      label: customVariantLabel(theme.variants, variant),
      appearance: variant.appearance,
      colors: variant.colors,
    })),
    custom: theme,
  }
}

/** Variant IDs stay local. Omit blank names so the editor can label them by appearance. */
export function serializeThemeFile(theme: ThemeDraft): string {
  const file = {
    version: THEME_FILE_VERSION,
    name: theme.name,
    variants: theme.variants.map(({ name, appearance, colors }) => ({
      name: name || undefined,
      appearance,
      colors,
    })),
  }
  return `${JSON.stringify(file, null, 2)}\n`
}

/** Reads Funkbild theme files, as `serializeThemeFile` writes them. */
export function importThemeSources(
  sources: readonly ThemeSource[],
): ThemeImport {
  const themes: ThemeDraft[] = []
  const errors: string[] = []
  for (const source of sources) {
    const result = parseThemeSource(source.text)
    if (isStringValue(result)) {
      errors.push(
        source.name
          ? t("{file}: {error}", { file: source.name, error: result })
          : result,
      )
    } else {
      themes.push(result)
    }
  }
  return { themes, errors }
}

/** Gives a theme name that doesn't collide with `taken`, adding " 2", " 3", … */
export function uniqueThemeName(
  name: string,
  taken: readonly string[],
): string {
  const names = new Set(taken.map((candidate) => candidate.toLowerCase()))
  if (!names.has(name.toLowerCase())) return name
  for (let index = 2; ; index += 1) {
    const suffix = ` ${index}`
    const candidate = `${truncateCodePoints(name, THEME_NAME_MAX_LENGTH - suffix.length)}${suffix}`
    if (!names.has(candidate.toLowerCase())) return candidate
  }
}

function parseThemeSource(text: string): ThemeDraft | string {
  if (new Blob([text]).size > THEME_SOURCE_MAX_BYTES) {
    return t("Theme files can be at most 256 KB.")
  }

  let json: unknown
  try {
    json = JSON.parse(text)
  } catch {
    return t("This isn't valid JSON.")
  }
  if (!isObjectRecord(json)) return t("Expected a theme object.")
  if (json.version === undefined) return t("Expected a Funkbild theme.")
  if (json.version !== THEME_FILE_VERSION) {
    return t("Unsupported theme file version.")
  }
  const name = isStringValue(json.name) ? json.name.trim() : ""
  if (!name || codePointLength(name) > THEME_NAME_MAX_LENGTH) {
    return t("A theme needs a name of 1 to {max} characters.", {
      max: THEME_NAME_MAX_LENGTH,
    })
  }

  const variants = parseThemeVariants(json.variants)
  if (isStringValue(variants)) return variants
  if (variants.length === 0) return t("A theme needs light or dark colors.")
  if (variants.length > MAX_THEME_VARIANTS) {
    return t("A theme can have at most {max} variants.", {
      max: MAX_THEME_VARIANTS,
    })
  }
  return { name, variants }
}

function parseThemeVariants(
  value: ContractJsonValue | undefined,
): CustomThemeVariant[] | string {
  if (!Array.isArray(value)) return t("Expected a list of variants.")
  const variants: CustomThemeVariant[] = []
  for (const entry of value) {
    if (!isObjectRecord(entry)) return t("Expected a list of variants.")
    const appearance = THEME_APPEARANCES.find(
      (candidate) => candidate === entry.appearance,
    )
    if (!appearance)
      return t('A variant\'s appearance must be "light" or "dark".')
    const colors = parseThemeColors(appearance, entry.colors ?? {})
    if (isStringValue(colors)) return colors
    variants.push({
      id: newThemeVariantId(variants),
      name: normalizeVariantName(entry.name),
      appearance,
      colors,
    })
  }
  return variants
}

/** A trimmed name that fits, or null for one that's missing or blank. */
export function normalizeVariantName(value: ContractJsonValue): string | null {
  if (!isStringValue(value)) return null
  return (
    truncateCodePoints(value.trim(), THEME_VARIANT_NAME_MAX_LENGTH).trim() ||
    null
  )
}

function parseThemeColors(
  appearance: ThemeAppearance,
  value: ContractJsonValue,
): ThemeColors | string {
  if (!isObjectRecord(value)) {
    return t("Expected {appearance} colors to be an object.", { appearance })
  }

  const background = value.background
  const backgroundColor = isStringValue(background)
    ? opaqueThemeColor(background, defaultThemeBackground(appearance))
    : defaultThemeBackground(appearance)
  if (!backgroundColor) {
    return t('"{value}" isn\'t a color.', { value: String(background) })
  }

  const overrides: UserThemeColors = {}
  for (const [key, color] of Object.entries(value)) {
    const role = THEME_COLOR_ROLES.find((candidate) => candidate === key)
    if (!role) return t('Unknown theme color "{key}".', { key })
    const normalized = isStringValue(color)
      ? opaqueThemeColor(color, backgroundColor)
      : null
    if (!normalized) {
      return t('"{value}" isn\'t a color.', { value: String(color) })
    }
    overrides[role] = normalized
  }
  return completeThemeColors(appearance, overrides)
}

function normalizeCustomThemes(value: unknown): CustomTheme[] {
  if (!Array.isArray(value)) return []
  const themes: CustomTheme[] = []
  for (const entry of value.slice(0, MAX_USER_THEMES)) {
    const theme = normalizeCustomTheme(entry)
    if (theme && !themes.some((existing) => existing.id === theme.id)) {
      themes.push(theme)
    }
  }
  return themes
}

function normalizeCustomTheme(value: unknown): CustomTheme | null {
  if (!isObjectRecord(value)) return null
  const { id, name } = value
  if (!isStringValue(id) || !USER_THEME_ID_RE.test(id)) return null
  if (!isStringValue(name) || !name.trim()) return null

  if (!Array.isArray(value.variants)) return null
  const variants = normalizeStoredVariants(value.variants)
  if (variants.length === 0) return null
  return {
    id,
    name: truncateCodePoints(name.trim(), THEME_NAME_MAX_LENGTH),
    variants,
    guided: value.guided === true,
  }
}

function normalizeStoredVariants(
  value: readonly ContractJsonValue[],
): CustomThemeVariant[] {
  const variants: CustomThemeVariant[] = []
  for (const entry of value.slice(0, MAX_THEME_VARIANTS)) {
    if (!isObjectRecord(entry)) continue
    const { id } = entry
    const appearance = THEME_APPEARANCES.find(
      (candidate) => candidate === entry.appearance,
    )
    const colors = normalizeStoredColors(entry.colors)
    if (
      !isStringValue(id) ||
      !USER_THEME_VARIANT_ID_RE.test(id) ||
      variants.some((existing) => existing.id === id) ||
      !appearance ||
      !colors
    ) {
      continue
    }
    variants.push({
      id,
      name: normalizeVariantName(entry.name),
      appearance,
      colors,
    })
  }
  return variants
}

function normalizeStoredColors(value: ContractJsonValue): ThemeColors | null {
  if (!isObjectRecord(value)) return null
  const colors = fieldValues(THEME_COLOR_ROLES, (role) => {
    const color = value[role]
    return isStringValue(color) && HEX_COLOR_RE.test(color) ? color : ""
  })
  return THEME_COLOR_ROLES.every((role) => colors[role]) ? colors : null
}

function randomHex(bytes: number): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(bytes)), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("")
}
