import type { JSX } from "@solidjs/web"
import { For, Show } from "solid-js"

import { FilterCarousel, FilterCarouselItem } from "@/ui/components/carousel"
import { Chip, ChipLink } from "@/ui/components/chip"
import { cn } from "@/ui/lib/utils"

export type FilterChipOption = {
  key: string | null
  label: string
  icon?: JSX.Element
}

const responsiveChipClass = cn(
  "h-9 px-3 text-sm leading-4",
  "[&_svg:not([class*='size-'])]:size-[18px] [&_[data-slot=game-icon]]:size-[18px]",
  "md:h-8 md:px-2.5 md:text-sm md:leading-4",
  "md:[&_svg:not([class*='size-'])]:size-4 md:[&_[data-slot=game-icon]]:size-4",
)

/**
 * The router marks every link to the current path `data-active`, query
 * ignored, so on a link chip the chip's own `data-active` look would light up
 * every chip of the rail. Link chips show their state through an
 * `aria-current` set here instead (the router leaves an authored one alone).
 */
const linkChipClass = cn(
  responsiveChipClass,
  "data-active:border-border data-active:bg-surface data-active:text-foreground-muted",
  "data-active:hover:border-border-strong data-active:hover:bg-surface-raised data-active:hover:text-foreground",
  "aria-[current=page]:border-transparent! aria-[current=page]:bg-border-strong! aria-[current=page]:text-foreground!",
)

type FilterChipRailProps = {
  options: readonly FilterChipOption[]
  activeKey: string | null
} & (
  | { href: (key: string | null) => string; onSelect?: never }
  | { href?: never; onSelect: (key: string | null) => void }
)

export function FilterChipRail(props: FilterChipRailProps) {
  return (
    <FilterCarousel class="min-w-0 flex-1">
      <For each={props.options} keyed={(option) => option.key}>
        {(option) => {
          const active = () => option().key === props.activeKey
          const content = () => (
            <>
              {option().icon}
              <span class={active() ? undefined : "max-md:sr-only"}>
                {option().label}
              </span>
            </>
          )
          return (
            <FilterCarouselItem>
              <Show
                when={props.href}
                fallback={
                  <Chip
                    class={responsiveChipClass}
                    data-active={active() ? "true" : undefined}
                    onClick={() => props.onSelect?.(option().key)}
                  >
                    {content()}
                  </Chip>
                }
              >
                {(href) => (
                  <ChipLink
                    class={linkChipClass}
                    aria-current={active() ? "page" : undefined}
                    href={href()(option().key)}
                  >
                    {content()}
                  </ChipLink>
                )}
              </Show>
            </FilterCarouselItem>
          )
        }}
      </For>
    </FilterCarousel>
  )
}
