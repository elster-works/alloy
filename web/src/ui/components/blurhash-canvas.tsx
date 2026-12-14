import { createEffect, createMemo, Show } from "solid-js"

import { createMediaCache } from "@/lib/media-cache"
import { decodeBlurHash, isBlurHash } from "@/ui/lib/blurhash"
import { cn } from "@/ui/lib/utils"

const DECODE_SIZE = 20
const cache = createMediaCache<Uint8ClampedArray>(256)

export function BlurHashCanvas(props: {
  hash: string | null | undefined
  /**
   * Known aspect ratio of the media the hash was sampled from. When set, the
   * canvas letterboxes like the media (object-contain) instead of stretching
   * over the frame, so the placeholder keeps the media's shape.
   */
  aspectRatio?: number
}) {
  let canvas: HTMLCanvasElement | undefined
  const contained = () =>
    props.aspectRatio !== undefined && props.aspectRatio > 0
  const size = createMemo(
    () => decodeSize(contained() ? props.aspectRatio : undefined),
    { equals: (a, b) => a.width === b.width && a.height === b.height },
  )
  const validHash = () =>
    props.hash && isBlurHash(props.hash) ? props.hash : null

  createEffect(
    () => ({ hash: validHash(), size: size() }),
    ({ hash, size: { width, height } }) => {
      if (!canvas || !hash) return
      const key = `${hash}:${width}x${height}`
      const pixels = cache.get(key) ?? decodeBlurHash(hash, width, height)
      cache.set(key, pixels)
      const context = canvas.getContext("2d")
      if (!context) return
      canvas.width = width
      canvas.height = height
      const imageData = context.createImageData(width, height)
      imageData.data.set(pixels)
      context.putImageData(imageData, 0, 0)
    },
  )

  return (
    <Show when={validHash()}>
      <canvas
        ref={(element) => (canvas = element)}
        width={size().width}
        height={size().height}
        aria-hidden="true"
        class={cn(
          "pointer-events-none absolute inset-0 size-full",
          contained() && "object-contain",
        )}
      />
    </Show>
  )
}

function decodeSize(aspectRatio: number | undefined) {
  const ratio = aspectRatio && Number.isFinite(aspectRatio) ? aspectRatio : 1
  // Keep the longer side at the decode size and match the media's shape.
  return {
    width:
      ratio >= 1 ? DECODE_SIZE : Math.max(1, Math.round(DECODE_SIZE * ratio)),
    height:
      ratio <= 1 ? DECODE_SIZE : Math.max(1, Math.round(DECODE_SIZE / ratio)),
  }
}
