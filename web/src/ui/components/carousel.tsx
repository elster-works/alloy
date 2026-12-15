import type { JSX } from "@solidjs/web"
import {
  Carousel,
  CarouselContent,
  CarouselItem,
  CarouselNext,
  CarouselPrevious,
  CarouselViewport,
} from "@ui-sdk/solid/carousel"
import { onCleanup } from "solid-js"

import { t } from "@/i18n"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

const controlClass = cn(
  buttonVariants({ variant: "ghost", size: "icon" }),
  "absolute top-1/2 -translate-y-1/2 touch-manipulation",
  "data-disabled:pointer-events-none data-disabled:hidden",
  "z-10 max-md:hidden rounded-none border-transparent bg-transparent",
  "text-foreground-muted shadow-none",
  "drop-shadow-[0_1px_2px_rgba(0,0,0,0.5)] transition-opacity",
  "hover:border-transparent hover:bg-transparent hover:text-foreground",
  "hover:shadow-none hover:drop-shadow-[0_1px_2px_rgba(0,0,0,0.5)]",
  "focus-visible:text-foreground",
  "md:pointer-events-none md:opacity-0",
  "md:group-hover:pointer-events-auto md:group-hover:opacity-100",
  "md:focus-visible:pointer-events-auto md:focus-visible:opacity-100",
  "[&_svg]:!size-4 [&_svg]:stroke-[2]",
)

/** Edge fade masks: soften clipped slides at whichever edges can scroll. */
const FADE_BOTH =
  "[mask-image:linear-gradient(to_right,transparent,black_2rem,black_calc(100%-2rem),transparent)]"
const FADE_LEFT =
  "[mask-image:linear-gradient(to_right,transparent,black_2rem)]"
const FADE_RIGHT =
  "[mask-image:linear-gradient(to_right,black_calc(100%-2rem),transparent)]"

function edgeFadeClass(canScrollPrev: boolean, canScrollNext: boolean) {
  if (canScrollPrev && canScrollNext) return FADE_BOTH
  if (canScrollPrev) return FADE_LEFT
  if (canScrollNext) return FADE_RIGHT
  return undefined
}

// The SDK makes slides less than half in view inert. Even a sliver of
// a filter at the faded edge must stay tappable and in the tab order.
// Observe the carousel container once instead of leaking one MutationObserver
// per chip item.
function keepSlidesInteractive(container: HTMLDivElement) {
  const strip = (el: Element) => {
    if (el.hasAttribute("inert")) el.removeAttribute("inert")
    if (el.hasAttribute("aria-hidden")) el.removeAttribute("aria-hidden")
  }
  for (const child of container.children) strip(child)
  const observer = new MutationObserver((records) => {
    for (const record of records) {
      if (record.target instanceof Element && record.target !== container) {
        strip(record.target)
      }
    }
  })
  observer.observe(container, {
    subtree: true,
    attributes: true,
    attributeFilter: ["inert", "aria-hidden"],
  })
  onCleanup(() => observer.disconnect())
}

export function FilterCarouselItem(props: { children: JSX.Element }) {
  return (
    <CarouselItem class="relative min-w-0 shrink-0 grow-0 basis-auto pl-2">
      {props.children}
    </CarouselItem>
  )
}

/** A free-scrolling row of filters with keyboard and edge-button navigation. */
export function FilterCarousel(props: {
  children: JSX.Element
  class?: string
}) {
  return (
    <Carousel align="start" dragFree class={cn("group relative", props.class)}>
      {(state) => (
        <>
          <CarouselViewport
            class={cn(
              "[contain:paint] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden",
              edgeFadeClass(state.canPrevious, state.canNext),
            )}
          >
            <CarouselContent ref={keepSlidesInteractive} class="-ml-2 flex">
              {props.children}
            </CarouselContent>
          </CarouselViewport>
          <CarouselPrevious
            class={cn(
              controlClass,
              "!left-2",
              state.pageCount === null && "!hidden",
            )}
            data-variant="ghost"
          >
            <ChevronLeftIcon />
            <span class="sr-only">{t("Previous slide")}</span>
          </CarouselPrevious>
          <CarouselNext
            class={cn(
              controlClass,
              "!right-2",
              state.pageCount === null && "!hidden",
            )}
            data-variant="ghost"
          >
            <ChevronRightIcon />
            <span class="sr-only">{t("Next slide")}</span>
          </CarouselNext>
        </>
      )}
    </Carousel>
  )
}
