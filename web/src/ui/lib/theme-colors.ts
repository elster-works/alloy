import type {
  UserThemeAppearance as ThemeAppearance,
  UserThemeColors,
} from "@/api/schema.gen"
import {
  THEME_COLOR_GROUPS,
  THEME_COLOR_ROLES,
  type ThemeColorRole,
} from "@/lib/contracts"
import { fieldValues } from "@/lib/field-values"
import { formatCssColor, parseCssColor, type Rgba } from "@/ui/lib/color"
import {
  BLACK,
  colorHex,
  colorOr,
  compositeColor,
  contrastSafeTintAlpha,
  ensureContrast,
  ensureTintedContrast,
  isDarkColor,
  mixColor,
  readableForeground,
  WHITE,
} from "@/ui/lib/theme-color-math"

export { THEME_APPEARANCES, THEME_COLOR_ROLES } from "@/lib/contracts"
export type { ThemeAppearance, ThemeColorRole }

/** Files can omit colors. The editor and CSS always use a complete palette. */
export type ThemeColors = Readonly<Required<UserThemeColors>>

/**
 * CSS custom properties each role sets. The theme inspector probes the same
 * list, so a role owns every property whose value follows it.
 */
export const THEME_COLOR_VARIABLES = {
  background: ["--neutral-0"],
  surface: ["--neutral-50"],
  surfaceRaised: ["--neutral-100"],
  input: ["--neutral-150"],
  border: ["--neutral-200"],
  borderStrong: ["--neutral-300"],
  borderEmphasis: ["--neutral-400"],
  textDim: ["--neutral-600"],
  textMuted: ["--neutral-700"],
  text: ["--neutral-900"],
  surfaceSunken: ["--surface-sunken"],
  textFaint: ["--foreground-faint"],
  accent: [
    "--accent",
    "--primary",
    "--accent-soft",
    "--accent-border",
    "--accent-glow",
  ],
  accentForeground: ["--accent-foreground", "--primary-foreground"],
  accentHover: ["--accent-hover"],
  accentActive: ["--accent-active"],
  accentDim: ["--accent-dim"],
  success: ["--success", "--success-soft"],
  warning: ["--warning", "--warning-soft"],
  danger: ["--danger", "--danger-soft", "--destructive"],
  info: ["--info", "--info-soft"],
  live: ["--live", "--live-soft"],
} as const satisfies Record<ThemeColorRole, readonly string[]>

/**
 * Where each derived step sits between background (0) and text (1), measured
 * off Alloy's own dark and light ramps. Which table applies depends on how
 * the background reads, so a dark "light" theme still gets dark spacing.
 */
const RAMP_POSITIONS = {
  surface: { dark: 0.046, light: 0.019 },
  surfaceRaised: { dark: 0.092, light: 0.038 },
  input: { dark: 0.144, light: 0.063 },
  border: { dark: 0.184, light: 0.114 },
  borderStrong: { dark: 0.264, light: 0.19 },
  borderEmphasis: { dark: 0.391, light: 0.367 },
  textDim: { dark: 0.655, light: 0.62 },
  textMuted: { dark: 0.782, light: 0.747 },
  textFaint: { dark: 0.598, light: 0.62 },
}

const STATUS_ROLES = THEME_COLOR_GROUPS.status
type StatusRole = (typeof STATUS_ROLES)[number]

/** Alloy's own anchors, used for whatever a theme leaves out. */
const DEFAULT_ANCHORS = {
  dark: {
    background: "oklch(0.135 0.004 285)",
    accent: "#b4a1fc",
    success: "oklch(0.72 0.19 145)",
    warning: "oklch(0.82 0.18 90)",
    danger: "oklch(0.65 0.24 25)",
    info: "oklch(0.72 0.15 230)",
    live: "oklch(0.65 0.25 25)",
  },
  light: {
    background: "oklch(0.99 0.002 285)",
    accent: "#654abb",
    success: "oklch(0.72 0.19 145)",
    warning: "oklch(0.62 0.15 75)",
    danger: "oklch(0.65 0.24 25)",
    info: "oklch(0.72 0.15 230)",
    live: "oklch(0.65 0.25 25)",
  },
} satisfies Record<
  ThemeAppearance,
  Record<"background" | "accent" | StatusRole, string>
>

/**
 * Opacity of the translucent accent tokens by how the background reads. Keep
 * these in sync with globals.css.
 */
const ACCENT_ALPHAS = {
  dark: { soft: 0.22, border: 0.55, glow: 0.38 },
  light: { soft: 0.12, border: 0.4, glow: 0.28 },
} satisfies Record<ThemeAppearance, Record<"soft" | "border" | "glow", number>>

export function defaultThemeBackground(appearance: ThemeAppearance): string {
  return DEFAULT_ANCHORS[appearance].background
}

export function defaultThemeAccent(appearance: ThemeAppearance): string {
  return DEFAULT_ANCHORS[appearance].accent
}

/** Canonical `#rrggbb` for any CSS color, or null when it isn't one. */
export function normalizeThemeColor(value: string): string | null {
  const color = parseCssColor(value)
  return color ? colorHex(color) : null
}

/** Every role as `#rrggbb`, the form custom themes are stored in. */
export function canonicalThemeColors(colors: ThemeColors): ThemeColors {
  return fieldValues(
    THEME_COLOR_ROLES,
    (role) => normalizeThemeColor(colors[role]) ?? colors[role],
  )
}

/**
 * Canonical `#rrggbb` for a color that may be translucent, flattened over the
 * background it will sit on. Null when the value isn't a color.
 */
export function opaqueThemeColor(
  value: string,
  background: string,
): string | null {
  const color = parseCssColor(value)
  if (!color) return null
  if (color.a >= 1) return colorHex(color)
  return colorHex(
    compositeColor(colorOr(background, "#000000"), color, color.a),
  )
}

/**
 * Fills in every role a theme leaves out. Text comes from the background,
 * the ramp sits between the two, and the accent family follows the accent.
 */
export function completeThemeColors(
  appearance: ThemeAppearance,
  overrides: UserThemeColors,
): ThemeColors {
  const anchors = DEFAULT_ANCHORS[appearance]
  const background = colorOr(
    overrides.background ?? anchors.background,
    anchors.background,
  )
  const tone = toneOf(background)
  const text = overrides.text
    ? colorOr(overrides.text, colorHex(defaultText(background)))
    : defaultText(background)
  const ramp = (role: keyof typeof RAMP_POSITIONS) =>
    overrides[role] ??
    colorHex(mixColor(background, text, RAMP_POSITIONS[role][tone]))
  const derivedRamp = {
    surface: ramp("surface"),
    surfaceRaised: ramp("surfaceRaised"),
    input: ramp("input"),
    border: ramp("border"),
    borderStrong: ramp("borderStrong"),
    borderEmphasis: ramp("borderEmphasis"),
    textDim: ramp("textDim"),
    textMuted: ramp("textMuted"),
    textFaint: ramp("textFaint"),
  }

  const accentValue = overrides.accent ?? anchors.accent
  const accentFamily = deriveAccentFamily(
    colorOr(accentValue, anchors.accent),
    background,
  )
  const status = (role: StatusRole) =>
    overrides[role] ??
    colorHex(ensureContrast(colorOr(anchors[role], "#808080"), background, 3))

  return {
    ...derivedRamp,
    background: overrides.background ?? colorHex(background),
    text: overrides.text ?? colorHex(text),
    surfaceSunken:
      overrides.surfaceSunken ??
      (tone === "dark"
        ? colorHex(mixColor(background, BLACK, 0.36))
        : derivedRamp.input),
    accent: accentValue,
    accentForeground:
      overrides.accentForeground ?? accentFamily.accentForeground,
    accentHover: overrides.accentHover ?? accentFamily.accentHover,
    accentActive: overrides.accentActive ?? accentFamily.accentActive,
    accentDim: overrides.accentDim ?? accentFamily.accentDim,
    ...fieldValues(STATUS_ROLES, status),
  }
}

/**
 * The guided "two colors" palette: a background and an accent, with the
 * accent nudged until it reads on that background and on its own tint.
 */
export function generateThemeColors(
  appearance: ThemeAppearance,
  background: string,
  accent: string,
): ThemeColors {
  const backgroundColor = colorOr(
    background,
    defaultThemeBackground(appearance),
  )
  return completeThemeColors(appearance, {
    background: colorHex(backgroundColor),
    accent: colorHex(fitAccent(accent, backgroundColor)),
  })
}

/**
 * Replaces a theme's accent with `seed`, adjusted for contrast against that
 * theme's background. Used for the server's accents on the Alloy theme, which
 * an admin picks without seeing every background they land on.
 */
export function withThemeAccent(
  colors: ThemeColors,
  seed: string,
): ThemeColors {
  const background = colorOr(colors.background, "#000000")
  const accent = fitAccent(seed, background)
  return {
    ...colors,
    accent: colorHex(accent),
    ...deriveAccentFamily(accent, background),
  }
}

/** Recomputes the accent family after the accent itself was edited. */
export function withDerivedAccentFamily(colors: ThemeColors): ThemeColors {
  return {
    ...colors,
    ...deriveAccentFamily(
      colorOr(colors.accent, defaultThemeAccent("dark")),
      colorOr(colors.background, "#000000"),
    ),
  }
}

/** Declarations for one appearance's selector block, two-space indented. */
export function themeColorDeclarations(colors: ThemeColors): string {
  const background = colorOr(colors.background, "#000000")
  const accent = colorOr(colors.accent, defaultThemeAccent("dark"))
  const alphas = ACCENT_ALPHAS[toneOf(background)]
  const alpha = (opacity: number) => formatCssColor({ ...accent, a: opacity })
  const midpoint = (first: string, second: string) =>
    colorHex(
      mixColor(colorOr(first, "#808080"), colorOr(second, "#808080"), 0.5),
    )

  const lines = [
    `--neutral-0: ${colors.background};`,
    `--neutral-50: ${colors.surface};`,
    `--neutral-100: ${colors.surfaceRaised};`,
    `--neutral-150: ${colors.input};`,
    `--neutral-200: ${colors.border};`,
    `--neutral-300: ${colors.borderStrong};`,
    `--neutral-400: ${colors.borderEmphasis};`,
    `--neutral-500: ${midpoint(colors.borderEmphasis, colors.textDim)};`,
    `--neutral-600: ${colors.textDim};`,
    `--neutral-700: ${colors.textMuted};`,
    `--neutral-800: ${midpoint(colors.textMuted, colors.text)};`,
    `--neutral-900: ${colors.text};`,
    `--surface-sunken: ${colors.surfaceSunken};`,
    `--foreground-faint: ${colors.textFaint};`,
    `--primary: ${colors.accent};`,
    `--primary-foreground: ${colors.accentForeground};`,
    `--accent: ${colors.accent};`,
    `--accent-hover: ${colors.accentHover};`,
    `--accent-active: ${colors.accentActive};`,
    `--accent-foreground: ${colors.accentForeground};`,
    `--accent-soft: ${alpha(contrastSafeTintAlpha(accent, background, alphas.soft, 4.55))};`,
    `--accent-border: ${alpha(alphas.border)};`,
    `--accent-glow: ${alpha(alphas.glow)};`,
    `--accent-dim: ${colors.accentDim};`,
    ...STATUS_ROLES.flatMap((role) => [
      `--${role}: ${colors[role]};`,
      `--${role}-soft: color-mix(in srgb, ${colors[role]} 12%, transparent);`,
    ]),
    `--destructive: ${colors.danger};`,
  ]
  return lines.map((line) => `  ${line}`).join("\n")
}

function toneOf(background: Rgba): ThemeAppearance {
  return isDarkColor(background) ? "dark" : "light"
}

/** Near-white or near-black text carrying a trace of the background's hue. */
function defaultText(background: Rgba): Rgba {
  const dark = isDarkColor(background)
  return ensureContrast(
    mixColor(background, dark ? WHITE : BLACK, dark ? 0.97 : 0.82),
    background,
    7,
  )
}

function fitAccent(seed: string, background: Rgba): Rgba {
  const tone = toneOf(background)
  return ensureTintedContrast(
    colorOr(seed, defaultThemeAccent(tone)),
    background,
    ACCENT_ALPHAS[tone].soft,
    4.5,
  )
}

function deriveAccentFamily(
  accent: Rgba,
  background: Rgba,
): Pick<
  ThemeColors,
  "accentForeground" | "accentHover" | "accentActive" | "accentDim"
> {
  const dark = isDarkColor(background)
  const foreground = readableForeground(accent)
  const shade = (lighter: boolean) =>
    colorHex(
      ensureContrast(
        mixColor(accent, lighter ? WHITE : BLACK, lighter ? 0.12 : 0.14),
        foreground,
        4.5,
      ),
    )
  return {
    accentForeground: colorHex(foreground),
    accentHover: shade(dark),
    accentActive: shade(!dark),
    accentDim: colorHex(mixColor(accent, background, 0.58)),
  }
}
