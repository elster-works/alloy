import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { cn } from "@/ui/lib/utils"

/**
 * Route-owned control row (filter/sort chips) that a page renders inline,
 * directly above the content it affects — instead of the global `AppHeader`,
 * which stays the same shape on every route.
 *
 * Two placement modes:
 * - `pinned` — a plain row for the `AppMainColumn`/`AppMainScroll` layout:
 *   the page structure keeps it above the scroll region, so it never moves
 *   and needs no `position: sticky`. Prefer this; sticky positioning inside
 *   scroll containers is unreliable in mobile WebKit.
 * - default (sticky) — for pages with content above the toolbar (banners,
 *   profile headers): bleeds edge to edge via negative margin/padding pairs
 *   matched to the shared content padding and pins to the top of the nearest
 *   scrolling ancestor once the page scrolls past it. Treat the pinning as a
 *   progressive enhancement on iOS.
 *
 * Sticky positioning and horizontal overflow live on SEPARATE elements:
 * a sticky element that is its own scroll container stops sticking in
 * WebKit (mobile Safari), so the outer div sticks and the inner row pans.
 *
 * With the default `rail`, controls never wrap or collapse: the row pans
 * horizontally when it overflows (scrollbar hidden), so every chip stays
 * visible at its natural width on narrow screens. Pass `rail={false}` when
 * a child manages its own horizontal overflow (e.g. a chip carousel).
 */
function PageToolbar(
  props: ComponentProps<"div"> & { rail?: boolean; pinned?: boolean },
) {
  const rest = omit(props, "class", "rail", "pinned", "children")
  const rail = () => props.rail ?? true

  return (
    <div
      data-slot="page-toolbar"
      class={cn(
        "bg-background",
        !props.pinned && "sticky top-0 z-10 -mx-[var(--app-content-padding)]",
        props.class,
      )}
      {...rest}
    >
      <div
        class={cn(
          // Fixed row height so every route's toolbar matches regardless of
          // whether it holds 32px chips or 28px dropdown triggers. Pinned or
          // not, it pads tighter than the page content does, so the controls
          // don't sit in a band taller than the app header above them.
          "flex min-h-14 min-w-0 items-center gap-1.5 px-[var(--app-content-padding)] pt-3 pb-4",
          rail() &&
            "no-scrollbar overflow-x-auto overflow-y-hidden [&>*]:shrink-0",
        )}
      >
        {props.children}
      </div>
    </div>
  )
}

export { PageToolbar }
