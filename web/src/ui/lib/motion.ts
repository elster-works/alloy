/**
 * Runs a Web Animations API animation on the shared duration token and
 * ease-out curve, or nothing (null) when the user prefers reduced motion.
 */
export function animateWithMotionTokens(
  element: HTMLElement,
  keyframes: PropertyIndexedKeyframes,
): Animation | null {
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
    return null
  }
  const tokens = getComputedStyle(element)
  return element.animate(keyframes, {
    duration: cssTimeToMs(tokens.getPropertyValue("--duration-base")) ?? 180,
    easing: tokens.getPropertyValue("--ease-out").trim() || "ease-out",
  })
}

/** "180ms" or ".18s" (production CSS is minified to the shorter form). */
function cssTimeToMs(value: string): number | null {
  const time = value.trim()
  const amount = Number.parseFloat(time)
  if (!Number.isFinite(amount)) return null
  if (time.endsWith("ms")) return amount
  if (time.endsWith("s")) return amount * 1000
  return null
}
