/** Anything `cn` accepts: strings, falsy values, nested arrays, and `{ class: on }` maps. */
export type ClassValue =
  | string
  | number
  | bigint
  | boolean
  | null
  | undefined
  | ClassDictionary
  | readonly ClassValue[]

interface ClassDictionary {
  [className: string]: boolean | null | undefined
}

/**
 * A UI SDK part's props with `class` narrowed to what `cn` merges (UI SDK
 * also takes a function of the part's state, which a wrapper that adds its
 * own classes can't merge).
 */
export type WithClass<Props> = Omit<Props, "class"> & { class?: ClassValue }

/**
 * Joins class names and resolves Tailwind conflicts so the last utility of a
 * kind wins: `cn("px-3 h-9", props.class)` with `px-4` passed in keeps only
 * `px-4`. See `mergeClassTokens` for which utility groups conflict.
 */
export function cn(...inputs: ClassValue[]): string {
  const tokens: string[] = []
  collectTokens(inputs, tokens)
  if (tokens.length < 2) return tokens.join(" ")

  const key = tokens.join(" ")
  const cached = mergeCache.get(key)
  if (cached !== undefined) return cached
  const merged = mergeClassTokens(tokens).join(" ")
  if (mergeCache.size >= MERGE_CACHE_LIMIT) mergeCache.clear()
  mergeCache.set(key, merged)
  return merged
}

/** Joins class names without resolving conflicts (what `cva` builds with). */
export function cx(...inputs: ClassValue[]): string {
  const tokens: string[] = []
  collectTokens(inputs, tokens)
  return tokens.join(" ")
}

export function sliderValue(value: number | readonly number[]): number {
  return typeof value === "number" ? value : (value[0] ?? 0)
}

// --- Token collection -------------------------------------------------------

const MERGE_CACHE_LIMIT = 1024
const mergeCache = new Map<string, string>()

function collectTokens(value: ClassValue, out: string[]): void {
  if (!value || value === true) return
  if (typeof value === "string") {
    for (const token of value.split(/\s+/)) if (token) out.push(token)
    return
  }
  if (typeof value === "number" || typeof value === "bigint") {
    out.push(String(value))
    return
  }
  if (isClassList(value)) {
    for (const entry of value) collectTokens(entry, out)
    return
  }
  for (const [name, on] of Object.entries(value)) {
    if (on) collectTokens(name, out)
  }
}

function isClassList(
  value: ClassDictionary | readonly ClassValue[],
): value is readonly ClassValue[] {
  return Array.isArray(value)
}

// --- Conflict resolution ----------------------------------------------------

/**
 * Keeps the last class of each conflict group under the same variants and
 * importance, and drops earlier ones that a later class covers (`p-2` covers
 * `px-*` and `pt-*`; `size-*` covers `w-*` and `h-*`; `rounded-*` covers
 * `rounded-t-*`). Classes it doesn't recognise are always kept.
 */
function mergeClassTokens(tokens: readonly string[]): string[] {
  const kept: string[] = []
  const taken = new Set<string>()
  for (let index = tokens.length - 1; index >= 0; index -= 1) {
    const token = tokens[index]
    if (token === undefined) continue
    const parsed = parseClass(token)
    if (parsed) {
      const { group, scope } = parsed
      const key = scope + group
      if (taken.has(key)) continue
      taken.add(key)
      for (const covered of CONFLICTS.get(group) ?? []) {
        taken.add(scope + covered)
      }
    }
    kept.push(token)
  }
  return kept.toReversed()
}

interface ParsedClass {
  /** Sorted variants plus importance, so `hover:focus:x` and `focus:hover:x` match. */
  scope: string
  group: string
}

function parseClass(token: string): ParsedClass | null {
  const segments = token.includes(":") ? splitVariants(token) : []
  let utility = segments.pop() ?? token
  let important = false
  if (utility.startsWith("!")) {
    important = true
    utility = utility.slice(1)
  } else if (utility.endsWith("!")) {
    important = true
    utility = utility.slice(0, -1)
  }
  if (/^-[a-z]/.test(utility)) utility = utility.slice(1)
  const group = classGroup(utility)
  if (!group) return null
  const variants = segments.sort().join(":")
  return { scope: `${variants}|${important ? "!" : ""}|`, group }
}

/** Splits on `:` outside brackets and parentheses (`has-[a:b]:x`, `[a:b]`). */
function splitVariants(token: string): string[] {
  const segments: string[] = []
  let depth = 0
  let start = 0
  for (let index = 0; index < token.length; index += 1) {
    const char = token[index]
    if (char === "[" || char === "(") depth += 1
    else if (char === "]" || char === ")") depth -= 1
    else if (char === ":" && depth === 0) {
      segments.push(token.slice(start, index))
      start = index + 1
    }
  }
  segments.push(token.slice(start))
  return segments
}

const KEYWORD_GROUPS = new Map<string, string>([
  ...words(
    "display",
    "block inline-block inline flex inline-flex table inline-table table-caption table-cell table-column table-column-group table-footer-group table-header-group table-row-group table-row flow-root grid inline-grid contents list-item hidden",
  ),
  ...words("position", "static fixed absolute relative sticky"),
  ...words("visibility", "visible invisible collapse"),
  ...words("isolation", "isolate isolation-auto"),
  ...words("sr", "sr-only not-sr-only"),
  ...words("text-transform", "uppercase lowercase capitalize normal-case"),
  ...words(
    "text-decoration-line",
    "underline overline line-through no-underline",
  ),
  ...words("font-style", "italic not-italic"),
  ...words("text-overflow", "truncate text-ellipsis text-clip"),
  ...words("font-smoothing", "antialiased subpixel-antialiased"),
  ...words(
    "flex-direction",
    "flex-row flex-row-reverse flex-col flex-col-reverse",
  ),
  ...words("flex-wrap", "flex-wrap flex-wrap-reverse flex-nowrap"),
  ...words("border-collapse", "border-collapse border-separate"),
  ["ring-inset", "ring-inset"],
  ["grow", "grow"],
  ["shrink", "shrink"],
  ["transition", "transition"],
  ["border", "border-w"],
  ["shadow", "shadow"],
  ["ring", "ring-w"],
  ["outline", "outline-style"],
])

/** Design-system utilities that set several properties; never merged. */
const UNMERGED = new Set(["font-display", "font-narrow"])

/** These utilities always conflict with others of the same prefix. */
const SIMPLE_PREFIXES = wordSet(
  "space-x space-y min-w max-w min-h max-h aspect",
  "z order basis flex grow shrink",
  "items self justify justify-items justify-self place-items place-content place-self",
  "col-span row-span grid-cols grid-rows grid-flow columns",
  "leading tracking whitespace break line-clamp list underline-offset",
  "opacity fill outline-offset mix-blend backdrop-blur blur",
  "appearance field-sizing cursor pointer-events select overscroll touch resize",
  "translate-x translate-y rotate origin will-change",
  "duration ease delay transition animate animation-duration fill-mode fade-in zoom-in",
  "slide-in-from-top slide-in-from-bottom slide-in-from-left slide-in-from-right",
)

type GroupResolver = (value: string) => string

const SPECIAL_PREFIXES = new Map<string, GroupResolver>([
  ["text", textGroup],
  ["bg", backgroundGroup],
  ["font", fontGroup],
  ["object", objectGroup],
  ["content", contentGroup],
  ["ring", (value) => (isWidth(value) ? "ring-w" : "ring-color")],
  [
    "ring-offset",
    (value) => (isWidth(value) ? "ring-offset-w" : "ring-offset-color"),
  ],
  ["outline", outlineGroup],
  ["shadow", shadowGroup],
  ["stroke", (value) => (isWidth(value) ? "stroke-w" : "stroke-color")],
  ["decoration", decorationGroup],
  ["border", (value) => borderGroup("", value)],
])

const CONFLICTS = new Map<string, readonly string[]>([
  // A font size sets its line height too, so it replaces an earlier leading.
  ["font-size", ["leading"]],
  ["rounded-t", ["rounded-tl", "rounded-tr"]],
  ["rounded-r", ["rounded-tr", "rounded-br"]],
  ["rounded-b", ["rounded-br", "rounded-bl"]],
  ["rounded-l", ["rounded-tl", "rounded-bl"]],
  ["rounded-s", ["rounded-ss", "rounded-es"]],
  ["rounded-e", ["rounded-se", "rounded-ee"]],
])

/** Register a shorthand and all the more specific utilities it replaces. */
function shorthand(name: string, covered: string[]): void {
  SIMPLE_PREFIXES.add(name)
  for (const prefix of covered) SIMPLE_PREFIXES.add(prefix)
  CONFLICTS.set(name, covered)
}

const SIDES = ["x", "y", "t", "r", "b", "l", "s", "e"]
for (const name of ["p", "m"]) {
  shorthand(
    name,
    SIDES.map((side) => name + side),
  )
  shorthand(
    name + "x",
    ["r", "l", "s", "e"].map((side) => name + side),
  )
  shorthand(name + "y", [name + "t", name + "b"])
}
for (const name of ["gap", "overflow", "scale"]) {
  shorthand(name, [name + "-x", name + "-y"])
}
shorthand("size", ["w", "h"])
shorthand("inset", [
  "inset-x",
  "inset-y",
  "top",
  "right",
  "bottom",
  "left",
  "start",
  "end",
])
shorthand("inset-x", ["right", "left", "start", "end"])
shorthand("inset-y", ["top", "bottom"])

const ROUNDED_SIDES = "t r b l s e tl tr br bl ss se es ee"
  .split(" ")
  .map((side) => `rounded-${side}`)
shorthand("rounded", ROUNDED_SIDES)
for (const name of ["rounded", ...ROUNDED_SIDES]) KEYWORD_GROUPS.set(name, name)

for (const side of SIDES) {
  KEYWORD_GROUPS.set(`border-${side}`, `border-w-${side}`)
  SPECIAL_PREFIXES.set(`border-${side}`, (value) =>
    borderGroup(`-${side}`, value),
  )
}
for (const name of ["border-w", "border-color"]) {
  CONFLICTS.set(
    name,
    SIDES.map((side) => `${name}-${side}`),
  )
  CONFLICTS.set(`${name}-x`, [`${name}-r`, `${name}-l`])
  CONFLICTS.set(`${name}-y`, [`${name}-t`, `${name}-b`])
}

function classGroup(utility: string): string | null {
  if (UNMERGED.has(utility)) return null
  // Arbitrary property: `[clip-path:inset(0)]`.
  if (utility.startsWith("[")) {
    const colon = utility.indexOf(":")
    return colon > 1 ? `arbitrary:${utility.slice(1, colon)}` : null
  }
  const keyword = KEYWORD_GROUPS.get(utility)
  if (keyword) return keyword

  // Try the longest prefix first. Skip a trailing dash with no value.
  for (
    let end = utility.lastIndexOf("-", utility.length - 2);
    end > 0;
    end = utility.lastIndexOf("-", end - 1)
  ) {
    const prefix = utility.slice(0, end)
    if (SIMPLE_PREFIXES.has(prefix)) return prefix
    const resolve = SPECIAL_PREFIXES.get(prefix)
    if (resolve) return resolve(utility.slice(end + 1))
  }
  return null
}

const FONT_SIZES = wordSet(
  "2xs xs sm base md lg xl 2xl 3xl 4xl 5xl 6xl 7xl 8xl 9xl",
)
const FONT_WEIGHTS = wordSet(
  "thin extralight light normal medium semibold bold extrabold black",
)
const SHADOW_SIZES = wordSet("2xs xs sm md lg xl 2xl none inner")
const BG_POSITIONS = wordSet(
  "bottom center left left-bottom left-top right right-bottom right-top top",
)
const ALIGN_CONTENT = wordSet(
  "normal center start end between around evenly baseline stretch",
)
const LINE_STYLES = wordSet("solid dashed dotted double")
const BORDER_STYLES = new Set([...LINE_STYLES, "none", "hidden"])

function textGroup(value: string): string {
  if (["left", "center", "right", "justify", "start", "end"].includes(value)) {
    return "text-align"
  }
  if (["wrap", "nowrap", "balance", "pretty"].includes(value))
    return "text-wrap"
  // Ignore a line-height modifier, preserving slashes inside arbitrary sizes.
  const size = value.startsWith("[")
    ? value.slice(0, value.lastIndexOf("]") + 1)
    : (value.split("/", 1)[0] ?? "")
  if (FONT_SIZES.has(size) || isArbitraryLength(size)) return "font-size"
  return "text-color"
}

function backgroundGroup(value: string): string {
  if (["fixed", "local", "scroll"].includes(value)) return "bg-attachment"
  if (["auto", "cover", "contain"].includes(value)) return "bg-size"
  if (value.startsWith("clip-")) return "bg-clip"
  if (value.startsWith("origin-")) return "bg-origin"
  if (value.startsWith("blend-")) return "bg-blend"
  if (/^(no-)?repeat/.test(value)) return "bg-repeat"
  if (BG_POSITIONS.has(value)) return "bg-position"
  if (/^(none|gradient-|linear-|radial|conic)/.test(value)) return "bg-image"
  if (/^\[(url\(|image:|[a-z-]*gradient\()/.test(value)) return "bg-image"
  return "bg-color"
}

function fontGroup(value: string): string {
  if (FONT_WEIGHTS.has(value) || /^\[(weight:)?\d+\]$/.test(value)) {
    return "font-weight"
  }
  return "font-family"
}

function objectGroup(value: string): string {
  return ["contain", "cover", "fill", "none", "scale-down"].includes(value)
    ? "object-fit"
    : "object-position"
}

function contentGroup(value: string): string {
  return ALIGN_CONTENT.has(value) ? "align-content" : "content"
}

function outlineGroup(value: string): string {
  if (BORDER_STYLES.has(value)) return "outline-style"
  return isWidth(value) ? "outline-w" : "outline-color"
}

function shadowGroup(value: string): string {
  return SHADOW_SIZES.has(value) ||
    /^\[(inset_)?-?(\d*\.?\d+[a-z]*|0)_/.test(value)
    ? "shadow"
    : "shadow-color"
}

function decorationGroup(value: string): string {
  if (LINE_STYLES.has(value) || value === "wavy") return "decoration-style"
  if (value === "auto" || value === "from-font" || isWidth(value)) {
    return "decoration-thickness"
  }
  return "decoration-color"
}

function borderGroup(side: string, value: string): string {
  if (!side && BORDER_STYLES.has(value)) return "border-style"
  if (!side && value.startsWith("spacing")) return "border-spacing"
  return isWidth(value) ? `border-w${side}` : `border-color${side}`
}

/** A bare number (`2`), or an arbitrary length (`[1.5px]`, `[length:...]`). */
function isWidth(value: string): boolean {
  return /^\d+(\.\d+)?$/.test(value) || isArbitraryLength(value)
}

function isArbitraryLength(value: string): boolean {
  if (!value.startsWith("[") || !value.endsWith("]")) return false
  const inner = value.slice(1, -1)
  if (inner.startsWith("length:")) return true
  return (
    /^-?\d*\.?\d+(px|r?em|%|ch|ex|lh|vh|vw|vmin|vmax|[sdl]vh|[sdl]vw)$/.test(
      inner,
    ) || /^(calc|min|max|clamp)\(/.test(inner)
  )
}

function wordSet(...groups: string[]): Set<string> {
  return new Set(groups.flatMap((group) => group.split(" ")))
}

function words(group: string, list: string): [string, string][] {
  return list.split(" ").map((word) => [word, group])
}
