import { createEffect, createSignal, onSettled, Show } from "solid-js"

import {
  waveformStatusLabel,
  type MediaWaveformStatus,
} from "@/lib/media-waveform"
import { cn } from "@/ui/lib/utils"

import { useElementSize } from "./use-element-size"

/** Peaks carry the strip; the centre line only suggests the zero crossing. */
const PEAK_ALPHA = 0.78
const LINE_ALPHA = 0.22

interface WaveformCanvasProps {
  peaks: Float32Array
  durationMs: number
  status: MediaWaveformStatus
  startMs?: number
  endMs?: number
  class?: string
}

type PaintInput = {
  width: number
  height: number
  peaks: Float32Array
  durationMs: number
  status: MediaWaveformStatus
  startMs: number
  endMs: number
  theme: number
}

/** Paints normalized audio peaks for the complete source or a visible range. */
export function WaveformCanvas(props: WaveformCanvasProps) {
  let canvas: HTMLCanvasElement | undefined
  const size = useElementSize(() => canvas)

  onSettled(() => subscribeThemeRevision())

  createEffect(
    (): PaintInput => ({
      width: size().width,
      height: size().height,
      peaks: props.peaks,
      durationMs: props.durationMs,
      status: props.status,
      startMs: props.startMs ?? 0,
      endMs: props.endMs ?? props.durationMs,
      theme: themeRevision(),
    }),
    (input) => {
      if (canvas) paintWaveform(canvas, input)
    },
  )

  return (
    <canvas
      ref={(element) => (canvas = element)}
      aria-hidden="true"
      class={cn("text-foreground block size-full", props.class)}
    />
  )
}

function paintWaveform(canvas: HTMLCanvasElement, input: PaintInput) {
  const context = canvas.getContext("2d")
  if (!context) return

  const { width: cssWidth, height: cssHeight, peaks, durationMs } = input
  const dpr = Math.max(1, window.devicePixelRatio || 1)
  const width = Math.max(1, Math.round(cssWidth * dpr))
  const height = Math.max(1, Math.round(cssHeight * dpr))
  if (canvas.width !== width) canvas.width = width
  if (canvas.height !== height) canvas.height = height
  context.clearRect(0, 0, canvas.width, canvas.height)
  if (!(cssWidth > 0) || !(cssHeight > 0)) return
  if (input.status !== "ready") return

  context.save()
  context.scale(dpr, dpr)
  // Canvas has no `currentColor`, so the waveform is painted in the
  // canvas' own text colour: the component styles it `text-foreground`
  // (callers can override), which keeps the ink readable on either palette.
  const ink = getComputedStyle(canvas).color
  context.strokeStyle = ink
  context.lineWidth = 1
  context.globalAlpha = LINE_ALPHA
  context.beginPath()
  context.moveTo(0, cssHeight / 2 + 0.5)
  context.lineTo(cssWidth, cssHeight / 2 + 0.5)
  context.stroke()

  const hasPeaks = peaks.length >= 2 && durationMs > 0
  if (!hasPeaks) {
    context.restore()
    return
  }

  const rangeStart = clampMs(input.startMs, durationMs)
  const rangeEnd = Math.max(rangeStart, clampMs(input.endMs, durationMs))
  const firstPeak = Math.max(
    0,
    Math.floor((rangeStart / durationMs) * (peaks.length / 2)),
  )
  const lastPeak = Math.min(
    peaks.length / 2,
    Math.max(
      firstPeak + 1,
      Math.ceil((rangeEnd / durationMs) * (peaks.length / 2)),
    ),
  )
  const peakCount = Math.max(1, lastPeak - firstPeak)
  const halfHeight = Math.max(1, cssHeight / 2 - 3)
  context.fillStyle = ink
  context.globalAlpha = PEAK_ALPHA

  for (let index = firstPeak; index < lastPeak; index++) {
    const minimum = peaks[index * 2] ?? 0
    const maximum = peaks[index * 2 + 1] ?? 0
    const x = ((index - firstPeak) / peakCount) * cssWidth
    const nextX = ((index - firstPeak + 1) / peakCount) * cssWidth
    const barWidth = Math.max(1, nextX - x)
    const top = Math.max(0, Math.min(1, maximum)) * halfHeight
    const bottom = Math.max(0, Math.min(1, -minimum)) * halfHeight
    const barHeight = Math.max(1, top + bottom)
    context.fillRect(x, cssHeight / 2 - top, barWidth, barHeight)
  }

  context.restore()
}

/** A revision the paint effect depends on, bumped by each theme change. */
const [themeRevision, setThemeRevision] = createSignal(0)
let themeObserver: MutationObserver | null = null
let themeSubscribers = 0

/**
 * Canvas paints pixels, so it can't follow a palette swap through CSS the way
 * elements do. A theme change either swaps the attributes on the root or
 * replaces the stylesheet overrides that accents, presets and the editor's
 * live preview write into the head; one observer serves every canvas.
 */
function subscribeThemeRevision(): () => void {
  themeSubscribers += 1
  if (!themeObserver) {
    themeObserver = new MutationObserver(() => {
      setThemeRevision((revision) => revision + 1)
    })
    themeObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    })
    themeObserver.observe(document.head, {
      childList: true,
      characterData: true,
      subtree: true,
    })
  }
  return () => {
    themeSubscribers -= 1
    if (themeSubscribers > 0) return
    themeObserver?.disconnect()
    themeObserver = null
  }
}

function clampMs(value: number, durationMs: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.min(durationMs, Math.max(0, value))
}

export function WaveformStatus(props: { status: MediaWaveformStatus }) {
  return (
    <Show when={waveformStatusLabel(props.status)}>
      {(label) => (
        <span class="text-foreground-faint pointer-events-none absolute inset-0 flex items-center justify-center text-[10px] font-medium tracking-wide uppercase">
          {label()}
        </span>
      )}
    </Show>
  )
}
