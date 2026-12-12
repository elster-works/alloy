import { useLocation } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onSettled, Show } from "solid-js"

import { useAppSearchStore } from "@/components/search/app-search"
import { SearchResultsPopover } from "@/components/search/search-results-popover"
import { UploadCenter } from "@/components/upload/upload-center"
import { t } from "@/i18n"
import { hasDesktopSlot } from "@/lib/desktop"
import { AlloyLogo } from "@/ui/components/alloy-logo"
import {
  AppHeader,
  AppHeaderActions,
  AppHeaderBrand,
  AppHeaderSearch,
} from "@/ui/components/app-header"
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import { useWindowEvent } from "@/ui/hooks/use-window-event"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"

import { DesktopReplacement } from "./desktop-replacement"
import { UserMenu } from "./user-menu"

/**
 * `uploads` adds the Upload button and the upload activity center; the shell
 * passes it for signed-in viewers while no editor is open.
 */
export function HomeHeader(props: { uploads?: boolean }) {
  const location = useLocation()
  const controls = hasDesktopSlot("window-controls")

  return (
    <AppHeader
      class={
        controls
          ? "desktop-titlebar md:[grid-template-columns:minmax(max-content,1fr)_minmax(0,36rem)_minmax(max-content,1fr)]"
          : undefined
      }
    >
      <AppHeaderBrand
        showText
        class="max-md:hidden"
        renderLogo={(logo) => (
          // The logo is an inline-flex span; inside a block anchor it sits on
          // a text baseline that reserves descender space below the mark. A
          // flex anchor has no line box, so the logo centers cleanly.
          <a href="/" aria-label={t("Home")} class="flex shrink-0 items-center">
            {logo}
          </a>
        )}
      >
        <HeaderNavigation />
      </AppHeaderBrand>
      <a
        href="/"
        data-slot="app-header-brand"
        aria-label={t("Home")}
        class="flex items-center justify-self-start pl-1.5 md:hidden"
      >
        <AlloyLogo size={32} />
      </a>
      <DesktopReplacement
        name="library-search"
        enabled={
          props.uploads === true && /^\/library\/?$/i.test(location.pathname)
        }
      >
        <WebSearch />
      </DesktopReplacement>
      <AppHeaderActions class={["h-full gap-2", { "md:pr-0": controls }]}>
        <Show when={props.uploads}>
          <div class="hidden items-center md:flex">
            <UploadCenter />
          </div>
        </Show>
        {/* Wide layouts keep the account menu at the foot of the sidebar. */}
        <UserMenu class="md:hidden" />
        <Show when={controls}>
          <div data-alloy-slot="window-controls" class="h-full shrink-0" />
        </Show>
      </AppHeaderActions>
    </AppHeader>
  )
}

function WebSearch() {
  const search = useAppSearchStore()
  let input: HTMLInputElement | undefined

  useWindowEvent("keydown", (event) => {
    if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "k") {
      return
    }
    event.preventDefault()
    input?.focus()
    input?.select()
  })

  return (
    <AppHeaderSearch
      ref={(el: HTMLInputElement) => (input = el)}
      value={search.query()}
      placeholder={t("Search...")}
      aria-label={t("Search")}
      autocomplete="off"
      spellcheck={false}
      onFocus={() => {
        if (search.query().trim().length > 0) search.setOpen(true)
      }}
      onInteractOutside={() => search.setOpen(false)}
      onInput={(event) => {
        search.setQuery(event.currentTarget.value)
      }}
      onClear={() => {
        const hadInputFocus = document.activeElement === input
        search.clear()
        // Keep focus so the user can keep typing without reaching
        // for the mouse after hitting the clear button.
        if (hadInputFocus) input?.focus()
      }}
    >
      <SearchResultsPopover />
    </AppHeaderSearch>
  )
}

function HeaderNavigation() {
  const history = useHeaderNavigationHistory()

  // A fresh tab has nowhere to go; two greyed-out arrows would only read as
  // broken controls, so they appear once there is history to move through.
  return (
    <Show when={history.canGoBack() || history.canGoForward()}>
      <TooltipProvider delay={300}>
        <div class="hidden items-center gap-1 md:flex">
          <HeaderNavigationButton
            label={t("Go back")}
            disabled={!history.canGoBack()}
            onClick={history.goBack}
          >
            <ChevronLeftIcon />
          </HeaderNavigationButton>
          <HeaderNavigationButton
            label={t("Go forward")}
            disabled={!history.canGoForward()}
            onClick={history.goForward}
          >
            <ChevronRightIcon />
          </HeaderNavigationButton>
        </div>
      </TooltipProvider>
    </Show>
  )
}

/** The depth the router stamps on a history entry (`_depth`), if any. */
function historyDepth(): number | null {
  const state: unknown = window.history.state
  return typeof state === "object" &&
    state !== null &&
    "_depth" in state &&
    typeof state._depth === "number" &&
    Number.isInteger(state._depth)
    ? state._depth
    : null
}

/**
 * The entry the app loaded on is the bottom of the stack, so Back never
 * leaves the app. Read when the shell's code loads, before any navigation.
 */
const baseDepth = historyDepth() ?? 0

function currentDepth(): number {
  // An entry whose state was written outside the router counts as the
  // bottom of the stack.
  const depth = historyDepth()
  return depth === null ? 0 : Math.max(0, depth - baseDepth)
}

function useHeaderNavigationHistory() {
  // Drive availability from the real history position rather than a
  // url-matching heuristic: matching on href misreads a fresh push to a
  // previously-seen url (e.g. going back to /library) as a "back" and wrongly
  // enables forward.
  const location = useLocation()
  const [position, setPosition] = createSignal({ index: 0, top: 0 })
  // A back/forward restores an entry and keeps the forward entries; a push
  // lands a new entry, which discards them, so its index becomes the top. A
  // replace keeps the depth and changes nothing.
  let traversing = false

  onSettled(() => {
    const onPopState = () => {
      traversing = true
    }
    window.addEventListener("popstate", onPopState)
    return () => window.removeEventListener("popstate", onPopState)
  })

  createEffect(
    () => [location.pathname, location.search, location.hash, location.state],
    () => {
      // The router writes the history entry after it commits the new
      // location, so the entry's depth is read once that write is done.
      const timer = setTimeout(() => {
        const index = currentDepth()
        const previous = position()
        if (index === previous.index) return
        const top = traversing ? Math.max(previous.top, index) : index
        traversing = false
        setPosition({ index, top })
      })
      return () => clearTimeout(timer)
    },
  )

  return {
    canGoBack: () => position().index > 0,
    canGoForward: () => position().index < position().top,
    goBack: () => {
      if (position().index > 0) window.history.back()
    },
    goForward: () => {
      if (position().index < position().top) window.history.forward()
    },
  }
}

function HeaderNavigationButton(props: {
  label: string
  onClick: () => void
  disabled: boolean
  children?: JSX.Element
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        type="button"
        aria-label={props.label}
        // `aria-disabled` rather than `disabled`: a disabled button can't be
        // reached by keyboard, so its tooltip would never show.
        aria-disabled={props.disabled ? "true" : undefined}
        onClick={() => {
          if (!props.disabled) props.onClick()
        }}
        class="text-foreground hover:bg-surface-raised focus-visible:ring-ring focus-visible:ring-offset-background active:text-foreground-dim aria-disabled:text-foreground-faint grid size-9 place-items-center rounded-full border-0 bg-transparent p-0 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-offset-2 aria-disabled:pointer-events-none aria-disabled:opacity-40 [&_svg]:size-5"
      >
        {props.children}
      </TooltipTrigger>
      <TooltipContent side="bottom">{props.label}</TooltipContent>
    </Tooltip>
  )
}
