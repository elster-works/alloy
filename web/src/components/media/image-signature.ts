const ascii = (bytes: Uint8Array, start: number, end: number) =>
  String.fromCharCode(...bytes.subarray(start, end))

/**
 * Whether the server takes this image as it is. It goes by the first bytes:
 * a PNG named .jpg and an animated WebP are refused there, although the
 * browser shows both.
 */
export async function isUploadableImage(
  file: Blob,
  contentType: string,
): Promise<boolean> {
  const head = new Uint8Array(await file.slice(0, 32).arrayBuffer())
  switch (contentType) {
    case "image/png":
      return ascii(head, 0, 8) === "\x89PNG\r\n\x1a\n"
    case "image/jpeg":
      return ascii(head, 0, 3) === "\xff\xd8\xff"
    case "image/webp": {
      if (ascii(head, 0, 4) !== "RIFF" || ascii(head, 8, 12) !== "WEBP")
        return false
      // Bit 2 of an extended file's flags marks an animation.
      const animated = ascii(head, 12, 16) === "VP8X" && (head[20] ?? 0) & 0x02
      return !animated
    }
    default:
      return false
  }
}
