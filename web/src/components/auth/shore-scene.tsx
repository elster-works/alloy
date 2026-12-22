import { createMemo, For } from "solid-js"

import { useMediaQuery } from "@/ui/hooks/use-media-query"

/**
 * The sign-in page's default backdrop: the logo as a landscape. A sun stands on
 * the horizon and its reflection breaks up in the water, printed as halftone
 * dots like the scenes on elster.sh. Everything is drawn in theme colors, so it
 * follows the theme without redrawing.
 */

interface Shore {
  width: number
  height: number
  /** Distance between two dots in a row. */
  pitch: number
  horizon: number
  sunX: number
  sunRadius: number
}

/** The sun stands beside the form. */
const LANDSCAPE: Shore = {
  width: 1600,
  height: 900,
  pitch: 8,
  horizon: 560,
  sunX: 1265,
  sunRadius: 175,
}

/** Phones have no room beside the form, so the sun rises above it. */
const PORTRAIT: Shore = {
  width: 900,
  height: 1600,
  pitch: 14,
  horizon: 470,
  sunX: 450,
  sunRadius: 220,
}

/** Dots come in this many sizes, one path each. */
const DOT_SIZES = 6

/**
 * The reflection from the logo (`regular.ink` in ui/brand/mark.json below the
 * horizon), in sun radii from the point under the sun.
 */
const REFLECTION = [
  [-1.01, 0],
  [0.25, 0],
  [1.42, 0.42],
  [-0.25, 0.92],
  [0.75, 1.25],
  [-1.33, 2.17],
  [-0.5, 1.33],
  [-1.67, 0.92],
  [-0.08, 0.42],
] as const

type Dots = ReadonlyArray<{ size: number; path: string }>

export function ShoreScene() {
  const portrait = useMediaQuery("(orientation: portrait)")
  const shore = () => (portrait() ? PORTRAIT : LANDSCAPE)
  const water = createMemo(() => printWater(shore()))
  const haze = createMemo(() => printHaze(shore()))

  return (
    <svg
      viewBox={`0 0 ${shore().width} ${shore().height}`}
      preserveAspectRatio="xMidYMid slice"
      aria-hidden="true"
      class="pointer-events-none absolute inset-0 size-full"
    >
      <path d={sunPath(shore())} class="fill-signal" />
      <DotPaths dots={haze()} class="stroke-background" />
      <DotPaths dots={water()} class="stroke-foreground opacity-40" />
    </svg>
  )
}

function DotPaths(props: { dots: Dots; class: string }) {
  return (
    <g class={props.class} fill="none" stroke-linecap="round">
      <For each={props.dots}>
        {(dots) => <path d={dots.path} stroke-width={dots.size} />}
      </For>
    </g>
  )
}

function sunPath({ sunX, sunRadius, horizon, pitch }: Shore): string {
  const base = horizon - pitch
  return `M${sunX - sunRadius} ${base}a${sunRadius} ${sunRadius} 0 0 1 ${2 * sunRadius} 0Z`
}

/** Dots in the background color that thin the sun out towards the horizon. */
function printHaze(shore: Shore): Dots {
  const { sunX, sunRadius, horizon, pitch } = shore
  const reach = sunRadius * 0.75
  return print(shore, horizon - pitch - reach, horizon, (x, y) => {
    if (Math.abs(x - sunX) > sunRadius + pitch) return 0
    return 0.75 * (1 - (horizon - pitch - y) / reach)
  })
}

function printWater(shore: Shore): Dots {
  const { sunX, sunRadius, horizon, height, pitch } = shore
  return print(shore, horizon, height + pitch, (x, y) => {
    if (y < horizon + pitch) return 0.65
    const depth = (y - horizon) / (height - horizon)
    if (
      inReflection((x - sunX) / sunRadius, (y - horizon - pitch) / sunRadius)
    ) {
      return 0.95 - 0.3 * depth
    }
    // Long, flat waves that grow taller towards the viewer.
    const rows = (y - horizon) / pitch
    const wave = noise(x / 170, (1.6 * rows) / (1 + 0.6 * depth))
    return 0.16 + 0.5 * Math.max(0, wave - 0.45)
  })
}

/**
 * Prints `tone` (0 to 1) between two heights as dots on a 45° screen. Each dot
 * is a line without length, which its round cap turns into a circle.
 */
function print(
  { width, pitch }: Shore,
  top: number,
  bottom: number,
  tone: (x: number, y: number) => number,
): Dots {
  const paths = Array.from({ length: DOT_SIZES + 1 }, () => "")
  const step = pitch / 2
  for (let row = Math.ceil(top / step); row * step < bottom; row += 1) {
    for (let x = (row % 2) * step; x < width + pitch; x += pitch) {
      const size = Math.round(tone(x, row * step) * DOT_SIZES)
      if (size > 0) paths[size] += `M${x} ${row * step}h0`
    }
  }
  return paths.flatMap((path, size) =>
    path ? [{ size: (size / DOT_SIZES) * pitch, path }] : [],
  )
}

/** Whether a point lies in the reflection, by counting the edges it crosses. */
function inReflection(x: number, y: number): boolean {
  let inside = false
  REFLECTION.forEach(([x1, y1], index) => {
    const [x2, y2] = REFLECTION.at(index - 1) ?? [x1, y1]
    if (y1 > y !== y2 > y && x < ((x2 - x1) * (y - y1)) / (y2 - y1) + x1) {
      inside = !inside
    }
  })
  return inside
}

/** Smooth noise between 0 and 1 that is the same on every visit. */
function noise(x: number, y: number): number {
  const column = Math.floor(x)
  const row = Math.floor(y)
  const u = ease(x - column)
  const v = ease(y - row)
  const top = mix(grain(column, row), grain(column + 1, row), u)
  const bottom = mix(grain(column, row + 1), grain(column + 1, row + 1), u)
  return mix(top, bottom, v)
}

function grain(column: number, row: number): number {
  const value = Math.sin(column * 127.1 + row * 311.7) * 43758.5453
  return value - Math.floor(value)
}

function ease(t: number): number {
  return t * t * (3 - 2 * t)
}

function mix(from: number, to: number, amount: number): number {
  return from + (to - from) * amount
}
