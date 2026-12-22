/** The range a slider moves in, all in the slider's own unit. */
export interface SliderRange {
  value: number
  min: number
  max: number
  /** Arrow keys. */
  step: number
  /** Page Up and Page Down, and the arrow keys with Shift. */
  pageStep: number
}

/** The parts of a `KeyboardEvent` a slider reads. */
export interface SliderKeyPress {
  key: string
  shiftKey: boolean
  altKey: boolean
  ctrlKey: boolean
  metaKey: boolean
}

/**
 * The value a key press moves a slider to, following the ARIA slider pattern
 * (https://www.w3.org/WAI/ARIA/apg/patterns/slider/), or null when the key
 * is not a slider's. At a bound the value stays the same, and the key still
 * belongs to the slider, so it must not scroll the page or reach a shortcut.
 */
export function sliderKeyValue(
  press: SliderKeyPress,
  range: SliderRange,
): number | null {
  // Browser and system shortcuts, such as Alt+Left for back.
  if (press.altKey || press.ctrlKey || press.metaKey) return null
  const { min, max } = range
  const arrowStep = press.shiftKey ? range.pageStep : range.step
  switch (press.key) {
    case "ArrowRight":
    case "ArrowUp":
      return moveBy(range, arrowStep)
    case "ArrowLeft":
    case "ArrowDown":
      return moveBy(range, -arrowStep)
    case "PageUp":
      return moveBy(range, range.pageStep)
    case "PageDown":
      return moveBy(range, -range.pageStep)
    case "Home":
      return hasRoom(range) ? min : range.value
    case "End":
      return hasRoom(range) ? max : range.value
    default:
      return null
  }
}

/** A clip shorter than the smallest cut leaves its trim nowhere to go. */
function hasRoom(range: SliderRange): boolean {
  return range.max >= range.min
}

function moveBy(range: SliderRange, delta: number): number {
  if (!hasRoom(range)) return range.value
  // Rounding keeps repeated steps of 0.1 from drifting to 0.30000000000000004.
  const next = Math.round((range.value + delta) * 1e6) / 1e6
  return Math.max(range.min, Math.min(range.max, next))
}

/**
 * Handles a key press on a slider: moves it, and keeps the key from
 * scrolling the page or reaching the shortcuts around the slider. Returns
 * whether the key was a slider's.
 */
export function handleSliderKey(
  event: KeyboardEvent,
  range: SliderRange,
  onChange: (value: number) => void,
): boolean {
  const next = sliderKeyValue(event, range)
  if (next === null) return false
  event.preventDefault()
  event.stopPropagation()
  if (next !== range.value) onChange(next)
  return true
}
