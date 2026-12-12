import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import { hasDesktopSlot } from "@/lib/desktop"
import { currentSession, currentUser } from "@/lib/session"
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
        </AppSidebarNav>
      </Show>
      <AppSidebarGroup class="mt-auto">
        <Show
          when={
            hasDesktopSlot("recording") && currentUser()?.status === "active"
          }
        >
          <div data-alloy-slot="recording" class="min-w-0" />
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
