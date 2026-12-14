/**
 * BlurHash (https://blurha.sh): validation, the average colour, and the
 * decoder. A hash is base83: one size flag (component counts),
 * one quantised maximum AC value, the DC term (average colour, 4 digits),
 * then 2 digits per AC term.
 */

const ALPHABET =
  "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz#$%*+,-.:;=?@[]^_{|}~"

function components(hash: string) {
  const size = ALPHABET.indexOf(hash.charAt(0))
  return { x: (size % 9) + 1, y: Math.floor(size / 9) + 1 }
}

export function isBlurHash(value: unknown): value is string {
  if (typeof value !== "string" || value.length < 6 || value.length > 166)
    return false
  const { x, y } = components(value)
  if (value.length !== 4 + 2 * x * y) return false
  for (const char of value) if (!ALPHABET.includes(char)) return false
  return true
}

/** The hash's DC term as an `rgb()` colour, or null for an invalid hash. */
export function blurHashAverageColor(hash: string): string | null {
  if (!isBlurHash(hash)) return null
  const value = decode83(hash.slice(2, 6))
  return `rgb(${value >> 16} ${(value >> 8) & 0xff} ${value & 0xff})`
}

/** RGBA pixels for a validated hash. */
export function decodeBlurHash(
  hash: string,
  width: number,
  height: number,
): Uint8ClampedArray {
  const { x, y } = components(hash)
  const dc = decode83(hash.slice(2, 6))
  const colors: [number, number, number][] = [
    [
      srgbToLinear(dc >> 16),
      srgbToLinear((dc >> 8) & 255),
      srgbToLinear(dc & 255),
    ],
  ]
  const scale = (decode83(hash.charAt(1)) + 1) / 166
  const ac = (digit: number) => {
    const value = (digit - 9) / 9
    return value * Math.abs(value) * scale
  }
  for (let offset = 6; offset < hash.length; offset += 2) {
    const value = decode83(hash.slice(offset, offset + 2))
    colors.push([
      ac(Math.floor(value / (19 * 19))),
      ac(Math.floor(value / 19) % 19),
      ac(value % 19),
    ])
  }

  // Reuse each horizontal and vertical basis across the whole image.
  const columns = basis(width, x)
  const rows = basis(height, y)
  const pixels = new Uint8ClampedArray(width * height * 4)
  let offset = 0
  for (const row of rows) {
    for (const column of columns) {
      let r = 0
      let g = 0
      let b = 0
      let index = 0
      for (let j = 0; j < row.length; j++) {
        const cy = row[j] ?? 0
        for (let i = 0; i < column.length; i++) {
          const cx = column[i] ?? 0
          const color = colors[index++]
          if (!color) continue
          const weight = cx * cy
          r += color[0] * weight
          g += color[1] * weight
          b += color[2] * weight
        }
      }
      pixels[offset++] = linearToSrgb(r)
      pixels[offset++] = linearToSrgb(g)
      pixels[offset++] = linearToSrgb(b)
      pixels[offset++] = 255
    }
  }
  return pixels
}

function basis(size: number, count: number) {
  const values: number[][] = []
  for (let pixel = 0; pixel < size; pixel++) {
    const row: number[] = []
    for (let i = 0; i < count; i++)
      row.push(Math.cos((Math.PI * pixel * i) / size))
    values.push(row)
  }
  return values
}

function decode83(value: string): number {
  let result = 0
  for (const char of value) result = result * 83 + ALPHABET.indexOf(char)
  return result
}

function srgbToLinear(value: number): number {
  const channel = value / 255
  return channel <= 0.04045
    ? channel / 12.92
    : ((channel + 0.055) / 1.055) ** 2.4
}

function linearToSrgb(value: number): number {
  const channel = Math.max(0, Math.min(1, value))
  return channel <= 0.0031308
    ? Math.trunc(channel * 12.92 * 255 + 0.5)
    : Math.trunc((1.055 * channel ** (1 / 2.4) - 0.055) * 255 + 0.5)
}
