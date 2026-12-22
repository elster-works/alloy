import { Show } from "solid-js"

import { BlurHashCanvas } from "@/ui/components/blurhash-canvas"
import { HalftonePicture } from "@/ui/components/halftone"
import { blurHashAverageColor } from "@/ui/lib/blurhash"
import { cn } from "@/ui/lib/utils"

/** The picture's blur hash while it loads, or halftone waves without one. */
export function MediaPlaceholder(props: {
  seed: string | number
  blurHash?: string | null
  /**
   * Known media aspect ratio. When set, the blurhash letterboxes to that
   * shape over its average color instead of stretching across a frame that
   * may not match the media.
   */
  aspectRatio?: number
  /** The frame it fills. */
  shape?: "card" | "banner"
  class?: string
}) {
  const color = () =>
    props.blurHash ? blurHashAverageColor(props.blurHash) : null

  return (
    <div
      aria-hidden="true"
      class={cn("bg-surface absolute inset-0 overflow-hidden", props.class)}
      style={{ background: color() ?? undefined }}
    >
      <Show
        when={color()}
        fallback={
          <HalftonePicture seed={props.seed} shape={props.shape ?? "card"} />
        }
      >
        <BlurHashCanvas hash={props.blurHash} aspectRatio={props.aspectRatio} />
      </Show>
    </div>
  )
}
