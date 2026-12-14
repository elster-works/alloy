import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { t } from "@/i18n"
import { divSlot, styledProps } from "@/ui/lib/styled"
import { cn } from "@/ui/lib/utils"

/** Target of the shell's skip link; every main variant carries it. */
const APP_MAIN_ID = "app-main"

function AppShell(props: ComponentProps<"div">) {
  const rest = omit(props, "class", "children")
  return (
    <div
      data-slot="app-shell"
      class={cn(
        "relative grid h-dvh w-full overflow-hidden bg-background",
        // Desktop gutters match the header's right edge, so the grid, the
        // toolbar, and the header controls end on one line.
        "[--app-content-padding:0.75rem] md:[--app-content-padding:1.5rem] xl:[--app-content-padding:2rem]",
        "[--app-popover-anchor-inset:calc(var(--app-content-padding)+5px)]",
        // Mobile: single column; navigation lives in a fixed bottom nav.
        "[grid-template-columns:1fr]",
        "[grid-template-rows:var(--header-h)_1fr]",
        "[grid-template-areas:'header''main']",
        // Desktop (md+): icon-only sidebar rail + main, header spans both.
        "md:[grid-template-columns:var(--sidebar-rail)_1fr]",
        "md:[grid-template-rows:var(--header-h)_1fr]",
        "md:[grid-template-areas:'header_header''sidebar_main']",
        "[&_[data-slot=app-sidebar]]:[grid-area:sidebar]",
        "[&_[data-slot=app-header]]:[grid-area:header]",
        "[&_[data-slot=app-main]]:[grid-area:main]",
        props.class,
      )}
      {...rest}
    >
      <a
        href={`#${APP_MAIN_ID}`}
        onClick={skipToMain}
        class={cn(
          // Out of the grid flow either way: absolute while hidden, fixed once
          // focused, so it never claims a grid cell.
          "fixed top-2 left-2 z-[100] not-focus:sr-only",
          "rounded-md border border-border bg-popover px-3 py-2 text-sm font-medium text-popover-foreground shadow-lg",
          "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
        )}
      >
        {t("Skip to content")}
      </a>
      {props.children}
      <span
        aria-hidden="true"
        data-slot="app-top-right-anchor"
        class="pointer-events-none fixed top-[calc(var(--header-h)+var(--app-content-padding))] right-[var(--app-popover-anchor-inset)] size-0"
      />
    </div>
  )
}

/**
 * Moves focus into the main region without following the fragment, which would
 * add a history entry the router treats as a navigation. `<main>` is not
 * focusable, so it takes a temporary tabindex that it drops again on blur.
 */
function skipToMain(event: MouseEvent) {
  event.preventDefault()
  const main = document.getElementById(APP_MAIN_ID)
  if (!main) return
  if (!main.hasAttribute("tabindex")) {
    main.setAttribute("tabindex", "-1")
    main.addEventListener("blur", () => main.removeAttribute("tabindex"), {
      once: true,
    })
  }
  main.focus()
}

const scrollRegionClass = cn(
  "overflow-x-hidden overflow-y-auto p-[var(--app-content-padding)]",
  // Clear the fixed mobile bottom-nav (hidden on md+) so the last row of
  // content isn't trapped behind it.
  "max-md:pb-[calc(var(--bottomnav-h)+env(safe-area-inset-bottom)+var(--app-content-padding))]",
)

/**
 * Main content region. It scrolls vertically and uses the shared 12px shell
 * inset on every side.
 */
function AppMain(props: ComponentProps<"main">) {
  return (
    <main
      id={APP_MAIN_ID}
      data-slot="app-main"
      {...styledProps(props, scrollRegionClass)}
    />
  )
}

/**
 * AppMain variant for pages that pin a toolbar above the scrolling region:
 * a non-scrolling column filling the main grid area. Render a pinned row
 * (e.g. `PageToolbar pinned`) followed by `AppMainScroll`. Pinning by
 * structure avoids `position: sticky` inside a scroll container, which is
 * unreliable in mobile WebKit.
 */
function AppMainColumn(props: ComponentProps<"main">) {
  return (
    <main
      id={APP_MAIN_ID}
      data-slot="app-main"
      {...styledProps(props, "flex min-h-0 flex-col overflow-hidden")}
    />
  )
}

/** Scrolling content region of `AppMainColumn`; carries AppMain's padding. */
const AppMainScroll = divSlot(
  "app-main-scroll",
  "min-h-0 flex-1",
  scrollRegionClass,
)

export { AppMain, AppMainColumn, AppMainScroll, AppShell }
