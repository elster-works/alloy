import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { RecordingActivity } from "@/components/desktop/recording-activity"
import { t } from "@/i18n"
import { activeDesktop, desktopLibrary } from "@/lib/desktop/active"
import { currentSession } from "@/lib/session"
import {
  AppSidebar,
  AppSidebarGroup,
  AppSidebarItem,
  AppSidebarItemIcon,
  AppSidebarItemLabel,
  AppSidebarNav,
  AppSidebarSeparator,
} from "@/ui/components/app-sidebar"
import {
  ClapperboardIcon,
  GamepadIcon,
  ImageIcon,
  LayersIcon,
  MonitorIcon,
} from "@/ui/icons"

import { useNavFlags } from "./use-nav-flags"
import { SidebarUserMenu } from "./user-menu"

/**
 * Permanent navigation: what everyone on the server shares, then the viewer's
 * Library, with the account row (which leads to the profile) pinned to the
 * bottom. Each row pairs a glyph with its label and highlights as a whole for
 * the current page.
 */
export function HomeSidebar() {
  const flags = useNavFlags()
  return (
    <AppSidebar class="hidden md:flex">
      <AppSidebarNav aria-label={t("Primary")}>
        <SidebarNavItem active={flags().isHome} label={t("Clips")} href="/">
          <ClapperboardIcon />
        </SidebarNavItem>
        <SidebarNavItem
          active={flags().isScreenshots}
          label={t("Screenshots")}
          href="/screenshots"
        >
          <ImageIcon />
        </SidebarNavItem>
        <SidebarNavItem
          active={flags().isGames}
          label={t("Games")}
          href="/games"
        >
          <GamepadIcon />
        </SidebarNavItem>
      </AppSidebarNav>
      <Show when={currentSession()}>
        <AppSidebarSeparator />
        <AppSidebarNav aria-label={t("Your content")}>
          <SidebarNavItem
            active={flags().isLibrary}
            label={t("Library")}
            href="/library"
          >
            <LayersIcon />
          </SidebarNavItem>
          <Show when={desktopLibrary()}>
            <SidebarNavItem
              active={flags().isLocal}
              label={t("Local captures")}
              href="/captures"
            >
              <MonitorIcon />
            </SidebarNavItem>
          </Show>
        </AppSidebarNav>
      </Show>
      <AppSidebarGroup class="mt-auto">
        <Show when={activeDesktop()?.recording} keyed>
          {(recording) => <RecordingActivity recording={recording} />}
        </Show>
        <SidebarUserMenu />
      </AppSidebarGroup>
    </AppSidebar>
  )
}

function SidebarNavItem(props: {
  active?: boolean
  label: string
  href: string
  children?: JSX.Element
}) {
  return (
    <AppSidebarItem active={props.active} href={props.href}>
      <AppSidebarItemIcon>{props.children}</AppSidebarItemIcon>
      <AppSidebarItemLabel>{props.label}</AppSidebarItemLabel>
    </AppSidebarItem>
  )
}
