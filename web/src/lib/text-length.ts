/** Length in Unicode code points, the unit the API's string limits use. */
export function codePointLength(text: string): number {
  let length = 0
  for (const _ of text) length++
  return length
}

/** Cut text to at most `max` code points without splitting a character. */
export function truncateCodePoints(text: string, max: number): string {
  return codePointLength(text) <= max
    ? text
    : Array.from(text).slice(0, max).join("")
}
