import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { currentSession } from "@/lib/session"
import {
  ClapperboardIcon,
  GamepadIcon,
  ImageIcon,
  LayersIcon,
} from "@/ui/icons"

import { useNavFlags } from "./use-nav-flags"

export function HeaderNav() {
  const flags = useNavFlags()
  return (
    <nav
      aria-label={t("Primary")}
      class="hidden h-full gap-1 md:col-start-2 md:flex xl:gap-2"
    >
      <HeaderLink
        href="/"
        active={flags().isHome}
        label={t("Clips")}
        icon={<ClapperboardIcon />}
      />
      <HeaderLink
        href="/screenshots"
        active={flags().isScreenshots}
        label={t("Screenshots")}
        icon={<ImageIcon />}
      />
      <HeaderLink
        href="/games"
        active={flags().isGames}
        label={t("Games")}
        icon={<GamepadIcon />}
      />
      <Show when={currentSession() && hasPermission("clips:read")}>
        <HeaderLink
          href="/library"
          active={flags().isLibrary}
          label={t("Library")}
          icon={<LayersIcon />}
        />
      </Show>
    </nav>
  )
}

function HeaderLink(props: {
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
      title={props.label}
      class="text-foreground-muted hover:text-foreground aria-[current=page]:text-accent focus-visible:ring-ring aria-[current=page]:after:bg-accent relative flex flex-1 items-center justify-center gap-2 px-2 text-sm font-semibold whitespace-nowrap transition-colors outline-none after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:rounded-t-full focus-visible:ring-2 focus-visible:ring-inset md:min-w-11 md:flex-none xl:px-3 [&_svg]:size-5 lg:[&_svg]:size-[18px]"
    >
      {props.icon}
      <span class="hidden lg:inline">{props.label}</span>
    </a>
  )
}
