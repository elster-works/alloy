import { useLocation } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, lazy, Loading, Show } from "solid-js"

import { HeaderSearch } from "@/components/search/header-search"
import { t } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { currentSession } from "@/lib/session"
import {
  AppHeader,
  AppHeaderActions,
  AppHeaderBrand,
  HEADER_ICON_BUTTON_CLASS_NAME,
} from "@/ui/components/app-header"
import { FunkbildLogo } from "@/ui/components/funkbild-logo"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import { ChevronLeftIcon, ChevronRightIcon } from "@/ui/icons"

import { HeaderNav } from "./header-nav"
import { UserMenu } from "./user-menu"

const GlobalUploadControl = lazy(() =>
  import("@/components/upload/global-upload-control").then((m) => ({
    default: m.GlobalUploadControl,
  })),
)

const UploadCenter = lazy(() =>
  import("@/components/upload/upload-center").then((m) => ({
    default: m.UploadCenter,
  })),
)

export function HomeHeader() {
  const isMobile = useIsMobile()
  // Phones upload from the bottom bar.
  const uploads = () =>
    !isMobile() &&
    currentSession() !== null &&
    hasPermission("clips:upload_draft")
  return (
    <AppHeader>
      <AppHeaderBrand class="max-md:hidden">
        <a
          href="/"
          aria-label={t("Home")}
          class="focus-visible:ring-ring flex items-center rounded-sm outline-none focus-visible:ring-2"
        >
          <FunkbildLogo
            size={28}
            showText
            spacing={8}
            textClassName="max-xl:hidden"
          />
        </a>
      </AppHeaderBrand>
      <a
        href="/"
        data-slot="app-header-brand"
        aria-label={t("Home")}
        class="flex items-center justify-self-start pl-1.5 md:hidden"
      >
        <FunkbildLogo size={32} />
      </a>
      <HeaderNav />
      {/* What comes and goes sits on the left, so nothing else moves. */}
      <AppHeaderActions class="h-full gap-2">
        <Show when={uploads()}>
          <Loading fallback={null}>
            <UploadCenter />
          </Loading>
        </Show>
        <HeaderNavigation />
        <HeaderSearch />
        <Show when={uploads()}>
          <Loading fallback={null}>
            <GlobalUploadControl variant="header" />
          </Loading>
        </Show>
        <UserMenu />
      </AppHeaderActions>
    </AppHeader>
  )
}

function HeaderNavigation() {
  const history = useHeaderNavigationHistory()

  // A fresh tab has nowhere to go; two greyed-out arrows would only read as
  // broken controls, so they appear once there is history to move through.
  return (
    <Show when={history.canGoBack() || history.canGoForward()}>
      <div class="hidden items-center gap-1 xl:flex">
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

  useEventListener(window, "popstate", () => {
    traversing = true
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
    <Tooltip delay={300}>
      <TooltipTrigger
        type="button"
        aria-label={props.label}
        // `aria-disabled` rather than `disabled`: a disabled button can't be
        // reached by keyboard, so its tooltip would never show.
        aria-disabled={props.disabled ? "true" : undefined}
        onClick={() => {
          if (!props.disabled) props.onClick()
        }}
        class={HEADER_ICON_BUTTON_CLASS_NAME}
      >
        {props.children}
      </TooltipTrigger>
      <TooltipContent side="bottom">{props.label}</TooltipContent>
    </Tooltip>
  )
}
