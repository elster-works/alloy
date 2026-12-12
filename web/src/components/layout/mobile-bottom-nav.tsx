import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { GlobalUploadControl } from "@/components/upload/global-upload-control"
import { t } from "@/i18n"
import { desktopLibrary } from "@/lib/desktop/active"
import {
  ClapperboardIcon,
  GamepadIcon,
  ImageIcon,
  LayersIcon,
  MonitorIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { useNavFlags } from "./use-nav-flags"

/**
 * Mobile primary navigation. Hidden on md+, where the sidebar rail takes over.
 * Account access lives in the header. This icon-only bar stays focused on
 * navigation.
 */
export function MobileBottomNav(props: { session: boolean }) {
  const flags = useNavFlags()

  return (
    <nav
      aria-label={t("Primary")}
      class={cn(
        "fixed inset-x-0 bottom-0 z-40 md:hidden",
        "bg-background border-border border-t",
        "pb-[env(safe-area-inset-bottom)]",
      )}
    >
      <div
        class={cn(
          "grid h-[var(--bottomnav-h)] items-stretch",
          desktopLibrary()
            ? "grid-cols-6"
            : props.session
              ? "grid-cols-5"
              : "grid-cols-4",
        )}
      >
        <BottomNavLink
          href="/"
          active={flags().isHome}
          label={t("Clips")}
          icon={<ClapperboardIcon />}
        />
        <BottomNavLink
          href="/screenshots"
          active={flags().isScreenshots}
          label={t("Screenshots")}
          icon={<ImageIcon />}
        />
        <Show when={props.session}>
          <GlobalUploadControl variant="mobile" />
        </Show>
        <BottomNavLink
          href="/games"
          active={flags().isGames}
          label={t("Games")}
          icon={<GamepadIcon />}
        />
        <BottomNavLink
          href="/library"
          active={flags().isLibrary}
          label={t("Library")}
          icon={<LayersIcon />}
        />
        <Show when={desktopLibrary()}>
          <BottomNavLink
            href="/captures"
            active={flags().isLocal}
            label={t("Local captures")}
            icon={<MonitorIcon />}
          />
        </Show>
      </div>
    </nav>
  )
}

const tabClass = cn(
  "relative flex items-center justify-center px-1",
  "[-webkit-tap-highlight-color:transparent]",
  "text-foreground-muted",
  "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
  "active:text-accent",
  "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
  // `data-open` is the upload control's open menu.
  // The router rewrites `data-active` on each navigation, so the hand-set
  // `aria-current` (which it leaves alone) carries the home-under-settings
  // case.
  "data-active:text-accent data-open:text-accent aria-[current=page]:text-accent",
  "[&_svg]:size-[22px]",
)

function BottomNavLink(props: {
  href: "/" | "/library" | "/games" | "/screenshots" | "/captures"
  active: boolean
  label: string
  icon: JSX.Element
}) {
  return (
    <a
      href={props.href}
      // The router manages `data-active` and `aria-current` on links by
      // path; these are set by hand for the cases it can't know (the home
      // feed under a settings address).
      data-active={props.active ? "" : undefined}
      aria-current={props.active ? "page" : undefined}
      aria-label={props.label}
      class={tabClass}
    >
      {props.icon}
    </a>
  )
}
