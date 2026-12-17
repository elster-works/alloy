import type { ComponentProps } from "@solidjs/web"
import { omit, Show } from "solid-js"

import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { Gamepad2Icon } from "@/ui/icons"
import { cva, type VariantProps } from "@/ui/lib/cva"
import { cn } from "@/ui/lib/utils"

const gameIconVariants = cva(
  "text-foreground-faint inline-flex shrink-0 items-center justify-center overflow-hidden rounded-sm",
  {
    variants: {
      size: {
        sm: "size-[18px]",
        md: "size-4",
        lg: "size-5",
      },
    },
    defaultVariants: { size: "md" },
  },
)

interface GameIconProps
  extends
    Omit<ComponentProps<"span">, "children">,
    VariantProps<typeof gameIconVariants> {
  src: string | null | undefined
  name: string
}

// Missing and broken artwork share a neutral fallback. Neither state paints
// a background, so wide logo slots don't become colored rectangles.
function GameIcon(props: GameIconProps) {
  const rest = omit(props, "src", "name", "size", "class")
  const image = useImageLoaded(() => props.src)

  return (
    <span
      aria-hidden="true"
      title={props.name}
      class={cn(gameIconVariants({ size: props.size }), props.class)}
      {...rest}
      data-slot="game-icon"
    >
      <Show
        when={props.src && image.status() !== "error" ? props.src : null}
        fallback={<Gamepad2Icon class="size-full max-h-8 max-w-8" />}
      >
        {(src) => (
          <img
            ref={image.ref}
            src={src()}
            alt=""
            loading="lazy"
            decoding="async"
            class="block size-full rounded-[3px] object-contain"
            onLoad={image.markLoaded}
            onError={image.markError}
          />
        )}
      </Show>
    </span>
  )
}

export { GameIcon }
