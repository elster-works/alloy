import type { JSX } from "@solidjs/web"
import { createSignal, createUniqueId, For, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import { Chip, ChipLink } from "@/ui/components/chip"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import {
  CheckIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
} from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

export type FilterChipOption = {
  key: string | null
  label: string
  /**
   * Called for each place the option shows (its chip, or on phones the menu
   * trigger and its menu item), since one element can't sit in two places.
   */
  renderIcon?: () => JSX.Element
}

const chipClass = cn(
  "h-8 px-2.5 text-sm leading-4",
  "[&_svg:not([class*='size-'])]:size-4 [&_[data-slot=game-icon]]:size-4",
)

/**
 * The router marks every link to the current path `data-active`, query
 * ignored, so on a link chip the chip's own `data-active` look would light up
 * every chip of the rail. Link chips show their state through an
 * `aria-current` set here instead (the router leaves an authored one alone).
 */
const linkChipClass = cn(
  chipClass,
  "data-active:bg-transparent data-active:text-foreground-muted",
  "data-active:hover:bg-surface-raised data-active:hover:text-foreground",
  "aria-[current=page]:bg-input! aria-[current=page]:text-foreground!",
)

type FilterChipRailProps = {
  options: readonly FilterChipOption[]
  activeKey: string | null
} & (
  | { href: (key: string | null) => string; onSelect?: never }
  | { href?: never; onSelect: (key: string | null) => void }
)

/**
 * One chip per option, the active one lit. Phones get a single menu in the
 * row's place instead: beside a toolbar's other controls, a row of chips
 * leaves a phone room for one or two options.
 */
export function FilterChipRail(props: FilterChipRailProps) {
  const isMobile = useIsMobile()
  return (
    <Show when={!isMobile()} fallback={<FilterChipMenu {...props} />}>
      <ChipScroller class="min-w-0 flex-1">
        <For each={props.options} keyed={(option) => option.key}>
          {(option) => (
            <div class="relative min-w-0 shrink-0 grow-0 basis-auto pl-0.5">
              <Show
                when={props.href}
                fallback={
                  <Chip
                    variant="ghost"
                    class={chipClass}
                    data-active={
                      option().key === props.activeKey ? "true" : undefined
                    }
                    onClick={() => props.onSelect?.(option().key)}
                  >
                    {option().renderIcon?.()}
                    {option().label}
                  </Chip>
                }
              >
                {(href) => (
                  <ChipLink
                    variant="ghost"
                    class={linkChipClass}
                    aria-current={
                      option().key === props.activeKey ? "page" : undefined
                    }
                    href={href()(option().key)}
                  >
                    {option().renderIcon?.()}
                    {option().label}
                  </ChipLink>
                )}
              </Show>
            </div>
          )}
        </For>
      </ChipScroller>
    </Show>
  )
}

/**
 * The phone form of the rail: a trigger lit like the rail's active chip,
 * showing the current option, and a menu of all of them. Link rails keep
 * links, so a choice is still a navigation.
 */
function FilterChipMenu(props: FilterChipRailProps) {
  const current = () =>
    props.options.find((option) => option.key === props.activeKey) ??
    props.options[0]
  return (
    <div class="min-w-0 flex-1">
      <DropdownMenu>
        <DropdownMenuTrigger
          render={(triggerProps) => (
            <Chip
              {...triggerProps}
              variant="ghost"
              data-active="true"
              class={cn(
                "h-9 max-w-full min-w-0 gap-1.5 px-3 text-sm leading-4",
                "[&_svg:not([class*='size-'])]:size-[18px] [&_[data-slot=game-icon]]:size-[18px]",
              )}
            />
          )}
        >
          {current()?.renderIcon?.()}
          <span class="min-w-0 truncate">{current()?.label}</span>
          <ChevronDownIcon class="size-3.5" />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="start"
          sideOffset={6}
          class="w-max! max-w-[calc(100vw-2rem)] min-w-48!"
        >
          <For each={props.options} keyed={(option) => option.key}>
            {(option) => {
              const active = () => option().key === props.activeKey
              return (
                <DropdownMenuItem
                  class={cn(
                    "w-full pr-8 text-left [&_[data-slot=game-icon]]:size-[18px]",
                    active() && "text-foreground",
                  )}
                  onSelect={() => props.onSelect?.(option().key)}
                  render={
                    props.href
                      ? (link) => (
                          <a {...link} href={props.href?.(option().key)} />
                        )
                      : undefined
                  }
                >
                  {option().renderIcon?.()}
                  <span class="min-w-0 truncate">{option().label}</span>
                  <Show when={active()}>
                    <CheckIcon class="absolute right-2.5" />
                  </Show>
                </DropdownMenuItem>
              )
            }}
          </For>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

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

/** Width of the edge fades; a page step keeps that much of the last view. */
const FADE_PX = 32

/** Edge fade masks: soften clipped chips at whichever edges can scroll. */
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

type Edges = { previous: boolean; next: boolean }

/**
 * A free-scrolling row of chips: the browser's own horizontal scroller (touch,
 * wheel and trackpad), edge fades and, on wider screens, previous and next
 * buttons that page by a view. Left and right arrows move focus between
 * chips, Home and End jump to the ends. The scroll position is read at most
 * once a frame, and from a ResizeObserver when the row or its chips resize.
 */
function ChipScroller(props: { children: JSX.Element; class?: string }) {
  const contentId = createUniqueId()
  const [edges, setEdges] = createSignal<Edges>(
    { previous: false, next: false },
    { equals: (a, b) => a.previous === b.previous && a.next === b.next },
  )
  let viewport: HTMLDivElement | undefined
  let content: HTMLDivElement | undefined

  onSettled(() => {
    const scroller = viewport
    const row = content
    if (!scroller || !row) return
    let frame = 0
    const read = () => {
      frame = 0
      const end = scroller.scrollWidth - scroller.clientWidth
      setEdges({
        previous: scroller.scrollLeft > 1,
        next: scroller.scrollLeft < end - 1,
      })
    }
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(read)
    }
    // Delivered after layout and before paint, so the first fade and buttons
    // show without a frame's delay and without forcing a layout.
    const observer = new ResizeObserver(read)
    observer.observe(scroller)
    observer.observe(row)
    scroller.addEventListener("scroll", onScroll, { passive: true })
    return () => {
      observer.disconnect()
      scroller.removeEventListener("scroll", onScroll)
      cancelAnimationFrame(frame)
    }
  })

  const scrollBy = (left: number) => {
    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches
    viewport?.scrollBy({ left, behavior: reduce ? "auto" : "smooth" })
  }

  const page = (direction: 1 | -1) => {
    if (!viewport) return
    const width = viewport.clientWidth
    scrollBy(direction * Math.max(width - 2 * FADE_PX, width / 2))
  }

  // The browser leaves a chip that is partly in view where it is, which can
  // be under an edge fade; bring it clear of the fades.
  const reveal = (item: Element) => {
    if (!viewport) return
    const view = viewport.getBoundingClientRect()
    const box = item.getBoundingClientRect()
    if (box.left < view.left + FADE_PX) {
      scrollBy(box.left - view.left - FADE_PX)
    } else if (box.right > view.right - FADE_PX) {
      scrollBy(box.right - view.right + FADE_PX)
    }
  }

  const onKeyDown = (event: KeyboardEvent) => {
    if (
      event.defaultPrevented ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return
    }
    const target = event.target
    if (!content || !(target instanceof Node)) return
    const items = [...content.children]
    const index = items.findIndex((item) => item.contains(target))
    if (index === -1) return
    const next =
      event.key === "ArrowLeft"
        ? index - 1
        : event.key === "ArrowRight"
          ? index + 1
          : event.key === "Home"
            ? 0
            : event.key === "End"
              ? items.length - 1
              : null
    if (next === null) return
    const item = items[next]
    const chip = item?.querySelector<HTMLElement>("a, button")
    if (!item || !chip) return
    event.preventDefault()
    chip.focus({ preventScroll: true })
    reveal(item)
  }

  // Tab scrolls a chip only as far as the row's edge, under the fade. Once
  // the browser has scrolled, bring it clear. Pointer focus is left alone:
  // moving a chip under a press would lose the click.
  const onFocusIn = (event: FocusEvent) => {
    const target = event.target
    if (!content || !(target instanceof Element)) return
    if (!target.matches(":focus-visible")) return
    const item = [...content.children].find((child) => child.contains(target))
    if (item) requestAnimationFrame(() => reveal(item))
  }

  return (
    <div class={cn("group relative", props.class)}>
      <div
        ref={viewport}
        class={cn(
          "relative overflow-x-auto overflow-y-hidden overscroll-x-contain",
          "[contain:paint] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden",
          edgeFadeClass(edges().previous, edges().next),
        )}
        onKeyDown={onKeyDown}
        onFocusIn={onFocusIn}
      >
        <div ref={content} id={contentId} class="-ml-0.5 flex w-max">
          {props.children}
        </div>
      </div>
      <button
        type="button"
        aria-controls={contentId}
        aria-disabled={edges().previous ? undefined : "true"}
        data-disabled={edges().previous ? undefined : ""}
        data-variant="ghost"
        class={cn(controlClass, "left-2")}
        onClick={() => page(-1)}
      >
        <ChevronLeftIcon />
        <span class="sr-only">{t("Previous slide")}</span>
      </button>
      <button
        type="button"
        aria-controls={contentId}
        aria-disabled={edges().next ? undefined : "true"}
        data-disabled={edges().next ? undefined : ""}
        data-variant="ghost"
        class={cn(controlClass, "right-2")}
        onClick={() => page(1)}
      >
        <ChevronRightIcon />
        <span class="sr-only">{t("Next slide")}</span>
      </button>
    </div>
  )
}
