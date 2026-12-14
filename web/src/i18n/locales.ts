import { fieldValues } from "../lib/field-values"
import { DE_MESSAGES } from "./catalogs/de"

export type { TranslationCatalog } from "./catalogs/catalog"

/** Add a locale here to include it in detection, settings, and validation. */
export const LOCALES = {
  en: { label: "English", languageTag: "en-US", messages: {} },
  de: { label: "Deutsch", languageTag: "de-DE", messages: DE_MESSAGES },
}

export type Locale = keyof typeof LOCALES

// SAFETY: Object.keys returns exactly the keys of this locally declared registry.
const SUPPORTED_LOCALES = Object.freeze(Object.keys(LOCALES) as Locale[])

const LOCALE_LABELS = fieldValues(
  SUPPORTED_LOCALES,
  (locale) => LOCALES[locale].label,
)

export { LOCALE_LABELS, SUPPORTED_LOCALES }
