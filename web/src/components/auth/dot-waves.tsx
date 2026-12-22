import { createMemo, For } from "solid-js"

import { useMediaQuery } from "@/ui/hooks/use-media-query"

/**
 * The sign-in page's default backdrop: still water printed as halftone dots,
 * like the scenes on elster.sh. It fades in from an empty top, and it's drawn in
 * the text color, so it follows the theme without redrawing.
 */

interface Sheet {
  width: number
  height: number
  /** Distance between two dots in a row. */
  pitch: number
}

const LANDSCAPE: Sheet = { width: 1600, height: 900, pitch: 8 }
const PORTRAIT: Sheet = { width: 900, height: 1600, pitch: 14 }

/** Dots come in this many sizes, one path each. */
const DOT_SIZES = 6

type Dots = ReadonlyArray<{ size: number; path: string }>

export function DotWaves() {
  const portrait = useMediaQuery("(orientation: portrait)")
  const sheet = () => (portrait() ? PORTRAIT : LANDSCAPE)
  const dots = createMemo(() => printWaves(sheet()))

  return (
    <svg
      viewBox={`0 0 ${sheet().width} ${sheet().height}`}
      preserveAspectRatio="xMidYMid slice"
      aria-hidden="true"
      class="stroke-foreground pointer-events-none absolute inset-0 size-full opacity-40"
      fill="none"
      stroke-linecap="round"
    >
      <For each={dots()}>
        {(dot) => <path d={dot.path} stroke-width={dot.size} />}
      </For>
    </svg>
  )
}

/**
 * Prints the waves on a 45° screen. Each dot is a line without length, which its
 * round cap turns into a circle.
 */
function printWaves({ width, height, pitch }: Sheet): Dots {
  const paths = Array.from({ length: DOT_SIZES + 1 }, () => "")
  const step = pitch / 2
  for (let row = 0; row * step < height + pitch; row += 1) {
    const y = row * step
    for (let x = (row % 2) * step; x < width + pitch; x += pitch) {
      const size = Math.round(waveTone(x, y / pitch, y / height) * DOT_SIZES)
      if (size > 0) paths[size] += `M${x} ${y}h0`
    }
  }
  return paths.flatMap((path, size) =>
    path ? [{ size: (size / DOT_SIZES) * pitch, path }] : [],
  )
}

/**
 * How dark the water is, from 0 to 1: long, flat waves that grow stronger and
 * taller towards the viewer. `depth` runs from 0 at the top to 1 at the bottom.
 */
function waveTone(x: number, row: number, depth: number): number {
  const wave = noise(x / 170, (1.6 * row) / (1 + 0.6 * depth))
  const fade = ease(Math.min(1, depth * 1.25))
  return fade * (0.18 + 0.7 * Math.max(0, wave - 0.42))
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
