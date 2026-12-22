import type { JSX } from "@solidjs/web"
import { lazy, Loading, Show } from "solid-js"

import { t } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { ownClipCapabilities } from "@/lib/clip-capabilities"
import {
  ClapperboardIcon,
  GamepadIcon,
  ImageIcon,
  LayersIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { useNavFlags } from "./use-nav-flags"

const GlobalUploadControl = lazy(() =>
  import("@/components/upload/global-upload-control").then((m) => ({
    default: m.GlobalUploadControl,
  })),
)

/**
 * Mobile primary navigation. Hidden on md+, where the header takes over.
 * Account access lives in the header. This icon-only bar stays focused on
 * navigation.
 */
export function MobileBottomNav(props: { session: boolean }) {
  const flags = useNavFlags()
  // Signed-out visitors keep the Library tab, which leads to sign-in. An
  // account that can't read or upload has no use for either entry.
  const uploads = () => props.session && ownClipCapabilities().upload
  const library = () => !props.session || hasPermission("clips:read")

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
          uploads() && library()
            ? "grid-cols-5"
            : uploads() || library()
              ? "grid-cols-4"
              : "grid-cols-3",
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
        <Show when={uploads()}>
          <Loading fallback={null}>
            <GlobalUploadControl variant="mobile" />
          </Loading>
        </Show>
        <BottomNavLink
          href="/games"
          active={flags().isGames}
          label={t("Games")}
          icon={<GamepadIcon />}
        />
        <Show when={library()}>
          <BottomNavLink
            href="/library"
            active={flags().isLibrary}
            label={t("Library")}
            icon={<LayersIcon />}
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
  href: "/" | "/library" | "/games" | "/screenshots"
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
