import { createMemo, For } from "solid-js"

import { stableHash } from "@/lib/contracts"
import { useMediaQuery } from "@/ui/hooks/use-media-query"

/**
 * Still water printed as halftone dots, like the scenes on elster.sh. It's drawn
 * in the text color, so it follows the theme without redrawing.
 */

interface Sheet {
  width: number
  height: number
  /** Distance between two dots in a row. */
  pitch: number
  /** How long the waves are. */
  stretch: number
  /** How dark a wave between 0 and 1 prints, by its depth between 0 and 1. */
  tone: (wave: number, depth: number) => number
}

/** Fades in from an empty top, so the page's logo stands on a clear sky. */
const pageTone: Sheet["tone"] = (wave, depth) =>
  ease(Math.min(1, depth * 1.25)) * (0.18 + 0.7 * Math.max(0, wave - 0.42))

/** Covers the whole sheet, with a little more contrast at small sizes. */
const mediaTone: Sheet["tone"] = (wave, depth) =>
  (0.3 + 0.7 * depth) * (0.18 + 0.85 * Math.max(0, wave - 0.38))

const SHEETS = {
  landscape: {
    width: 1600,
    height: 900,
    pitch: 8,
    stretch: 170,
    tone: pageTone,
  },
  portrait: {
    width: 900,
    height: 1600,
    pitch: 14,
    stretch: 170,
    tone: pageTone,
  },
  // Wider than the frames they fill, so every seed can show another part.
  card: { width: 1920, height: 360, pitch: 8, stretch: 95, tone: mediaTone },
  banner: { width: 2400, height: 400, pitch: 8, stretch: 170, tone: mediaTone },
} satisfies Record<string, Sheet>

/** Dots come in this many sizes. */
const DOT_SIZES = 6

/** Pixels per sheet unit of a picture, enough for dense screens. */
const PICTURE_SCALE = 1.5

/** The backdrop of a page: waves that rise towards the bottom. */
export function HalftoneBackdrop() {
  const portrait = useMediaQuery("(orientation: portrait)")
  const sheet = () => (portrait() ? SHEETS.portrait : SHEETS.landscape)
  const paths = createMemo(() => {
    const bySize = new Map<number, string>()
    // A dot is a line without length, which its round cap turns into a circle.
    printWaves(sheet(), (x, y, size) => {
      bySize.set(size, `${bySize.get(size) ?? ""}M${x} ${y}h0`)
    })
    return [...bySize]
  })

  return (
    <svg
      viewBox={`0 0 ${sheet().width} ${sheet().height}`}
      preserveAspectRatio="xMidYMid slice"
      aria-hidden="true"
      class="stroke-foreground pointer-events-none absolute inset-0 size-full opacity-40"
      fill="none"
      stroke-linecap="round"
    >
      <For each={paths()}>
        {([size, path]) => <path d={path} stroke-width={size} />}
      </For>
    </svg>
  )
}

/** Stands in for a missing picture; the seed picks the stretch of water. */
export function HalftonePicture(props: {
  seed: string | number
  shape: "card" | "banner"
}) {
  return (
    <div
      aria-hidden="true"
      class="bg-foreground pointer-events-none absolute inset-0 mask-cover opacity-40"
      style={{
        "mask-image": pictureMask(props.shape),
        "mask-position": `${stableHash(props.seed) % 101}% 50%`,
      }}
    />
  )
}

const pictureMasks = new Map<string, string>()

/**
 * A sheet as a CSS mask. A bitmap that every picture shares, because a grid of
 * them drawn as thousands of vector dots each makes scrolling stutter.
 */
function pictureMask(shape: "card" | "banner"): string | undefined {
  const known = pictureMasks.get(shape)
  if (known) return known

  const sheet = SHEETS[shape]
  const canvas = document.createElement("canvas")
  canvas.width = sheet.width * PICTURE_SCALE
  canvas.height = sheet.height * PICTURE_SCALE
  const context = canvas.getContext("2d")
  if (!context) return undefined
  context.scale(PICTURE_SCALE, PICTURE_SCALE)
  printWaves(sheet, (x, y, size) => {
    context.moveTo(x + size / 2, y)
    context.arc(x, y, size / 2, 0, 2 * Math.PI)
  })
  context.fill()
  // A blob, so not every picture's style repeats the whole bitmap.
  const png = atob(canvas.toDataURL().replace(/^.*,/, ""))
  const bytes = Uint8Array.from(png, (char) => char.charCodeAt(0))
  const blob = new Blob([bytes], { type: "image/png" })
  const mask = `url(${URL.createObjectURL(blob)})`
  pictureMasks.set(shape, mask)
  return mask
}

/**
 * Prints the waves on a 45° screen, one `dot` at a time. They are long and flat,
 * and grow taller towards the viewer.
 */
function printWaves(
  { width, height, pitch, stretch, tone }: Sheet,
  dot: (x: number, y: number, size: number) => void,
): void {
  const step = pitch / 2
  for (let row = 0; row * step < height + pitch; row += 1) {
    const y = row * step
    const depth = y / height
    const waveRow = (1.6 * y) / pitch / (1 + 0.6 * depth)
    for (let x = (row % 2) * step; x < width + pitch; x += pitch) {
      const wave = noise(x / stretch, waveRow)
      const size = Math.round(tone(wave, depth) * DOT_SIZES)
      if (size > 0) dot(x, y, (size / DOT_SIZES) * pitch)
    }
  }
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
