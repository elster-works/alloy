// Constants, limits and small validators the server's contract implies but
// the OpenAPI types cannot carry.

import type { AccentColors, UserThemeColors } from "@/api/schema.gen"

export type {
  AccentColors as ThemeAccents,
  MediaFilter,
} from "@/api/schema.gen"

// --- JSON values -----------------------------------------------------------

type ContractJsonPrimitive = string | number | boolean | null | undefined

export type ContractJsonValue =
  | ContractJsonPrimitive
  | ContractJsonValue[]
  | { [key: string]: ContractJsonValue }

export function isObjectRecord(
  value: unknown,
): value is Record<string, ContractJsonValue> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

export function isStringValue(value: unknown): value is string {
  return typeof value === "string"
}

// --- Colours ---------------------------------------------------------------

export function stableHash(seed: string | number): number {
  const value = String(seed)
  let hash = 0
  for (let i = 0; i < value.length; i++) {
    hash = (hash * 31 + value.charCodeAt(i)) >>> 0
  }
  return hash
}

export function stableHue(seed: string | number): number {
  return stableHash(seed) % 360
}

// --- Games -----------------------------------------------------------------

/** Synthetic game collection containing public clips without a game id. */
export const UNCATEGORISED_GAME_ID = "00000000-0000-4000-8000-000000000000"
export const UNCATEGORISED_GAME_SLUG = "uncategorised"

// --- Media -----------------------------------------------------------------

export const ACCEPTED_MEDIA_CONTENT_TYPES = [
  "video/mp4",
  "image/jpeg",
  "image/png",
  "image/webp",
] as const
export type AcceptedMediaContentType =
  (typeof ACCEPTED_MEDIA_CONTENT_TYPES)[number]

export const MEDIA_FILTERS = ["all", "video", "image"] as const

// --- Tags ------------------------------------------------------------------

/** Longest a single hashtag may be, in characters (after sanitizing). */
const CLIP_TAG_MAX_LENGTH = 50
/** Most hashtags a single clip may carry. */
const CLIP_TAGS_MAX = 10

/**
 * Canonicalize a raw hashtag into its stored form: drop a leading `#`, strip
 * anything that isn't a letter/number/underscore, and lowercase so `#Ace` and
 * `#ace` collapse to one tag. Returns the bare tag, truncated to the max
 * length, or an empty string if nothing usable remains.
 */
export function sanitizeTag(value: string): string {
  return value
    .replace(/^#+/, "")
    .replace(/[^\p{L}\p{N}_]/gu, "")
    .toLowerCase()
    .slice(0, CLIP_TAG_MAX_LENGTH)
}

/**
 * Sanitize, de-duplicate, and cap a list of raw hashtags into the canonical
 * tag list persisted on a clip. Empty results are dropped; order of first
 * appearance is preserved.
 */
export function normalizeTags(values: readonly string[]): string[] {
  const seen = new Set<string>()
  const tags: string[] = []
  for (const value of values) {
    const tag = sanitizeTag(value)
    if (!tag || seen.has(tag)) continue
    seen.add(tag)
    tags.push(tag)
    if (tags.length >= CLIP_TAGS_MAX) break
  }
  return tags
}

// --- Renditions ------------------------------------------------------------

/**
 * Auto-derived rendition names for a set of tiers/steps, in input order.
 * Base name is `${height}p`; fps is appended only when tiers of the same
 * height differ in fps, and the codec suffix only when names still collide
 * (same height and fps) — minimal disambiguation, so names stay stable
 * URL-safe slugs like "1080p", "1080p60", or "1080p-hevc".
 */
export function deriveRenditionNames(
  entries: readonly { height: number; fps: number; codec: string }[],
): string[] {
  const fpsByHeight = new Map<number, Set<number>>()
  for (const entry of entries) {
    const fpsSet = fpsByHeight.get(entry.height) ?? new Set<number>()
    fpsSet.add(entry.fps)
    fpsByHeight.set(entry.height, fpsSet)
  }
  const baseName = (entry: { height: number; fps: number }) =>
    (fpsByHeight.get(entry.height)?.size ?? 0) > 1
      ? `${entry.height}p${entry.fps}`
      : `${entry.height}p`
  const counts = new Map<string, number>()
  for (const entry of entries) {
    const name = baseName(entry)
    counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  return entries.map((entry) => {
    const name = baseName(entry)
    return (counts.get(name) ?? 0) > 1 ? `${name}-${entry.codec}` : name
  })
}

/**
 * Orders renditions best first: taller, then higher frame rate. Ties (tiers
 * that differ only in codec) compare equal, so a stable sort keeps their
 * order. The admin ladder, the encoder, and the player menu all list
 * renditions in this order.
 */
export function compareRenditions(
  a: { height: number; fps: number },
  b: { height: number; fps: number },
): number {
  return b.height - a.height || b.fps - a.fps
}

// --- Auth ------------------------------------------------------------------

export const USERNAME_MIN_LENGTH = 1
export const USERNAME_MAX_LENGTH = 24

// Display names are optional and free-form, so they get more room than the
// handle. Clearing one is sending an empty string, which stores null.
export const DISPLAY_NAME_MAX_LENGTH = 48

export const AUTH_ERROR_CODES = {
  accountReactivationRequired: "account_reactivation_required",
  accountBanned: "account_banned",
} as const

/**
 * Login page query flag set by an OIDC sign-in whose username claim matched an
 * existing user. It only tells the page to look up the pending OAuth link,
 * which decides what shows.
 */
export const OAUTH_LINK_QUERY_KEY = "link"

// --- Webhooks --------------------------------------------------------------

/**
 * Where a webhook delivers. Discord and Fluxer receive a message containing
 * the clip link; "generic" receives a signed JSON envelope.
 */
export const WEBHOOK_PROVIDERS = ["discord", "fluxer", "generic"] as const

// --- Themes ----------------------------------------------------------------

export const THEME_MODES = ["system", "light", "dark"] as const
export const THEME_APPEARANCES = ["light", "dark"] as const

/** The editor and the color inspector rely on this order. */
export const THEME_COLOR_GROUPS = {
  surfaces: [
    "background",
    "surface",
    "surfaceRaised",
    "surfaceSunken",
    "input",
  ],
  borders: ["border", "borderStrong", "borderEmphasis"],
  text: ["text", "textMuted", "textDim", "textFaint"],
  accent: [
    "accent",
    "accentForeground",
    "accentHover",
    "accentActive",
    "accentDim",
  ],
  status: ["success", "warning", "danger", "info", "live"],
} as const satisfies Record<string, readonly (keyof UserThemeColors)[]>

export const THEME_COLOR_ROLES = Object.values(THEME_COLOR_GROUPS).flat()
export type ThemeColorRole = (typeof THEME_COLOR_ROLES)[number]

export const NO_THEME_ACCENTS: Readonly<AccentColors> = Object.freeze({
  light: null,
  dark: null,
})

export const THEME_NAME_MAX_LENGTH = 48
export const THEME_VARIANT_NAME_MAX_LENGTH = 32
export const MAX_USER_THEMES = 50
/** Room for a light variant and several dark ones, as Catppuccin has. */
export const MAX_THEME_VARIANTS = 8

export const HEX_COLOR_RE = /^#[0-9a-f]{6}$/
export const USER_THEME_ID_RE = /^custom-[0-9a-f]{8,32}$/
export const USER_THEME_VARIANT_ID_RE = /^[a-z0-9]{1,16}$/

function isNullableHexColor(value: unknown): value is string | null {
  return (
    value === null || (typeof value === "string" && HEX_COLOR_RE.test(value))
  )
}

export function parseThemeAccents(value: unknown): AccentColors | null {
  if (!isObjectRecord(value)) return null
  const { light, dark } = value
  if (!isNullableHexColor(light) || !isNullableHexColor(dark)) return null
  return { light, dark }
}

// --- Upload limits ---------------------------------------------------------

// Bound memory use even when an administrator raises an upload limit.
export const UPLOAD_MAX_BYTES = 1024 * 1024 * 1024
export const UPLOAD_MAX_PIXELS = 256_000_000

export const UPLOAD_TTL_MIN_SEC = 60
export const UPLOAD_TTL_MAX_SEC = 24 * 60 * 60
