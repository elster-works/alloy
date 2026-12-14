import type { ComponentProps, JSX } from "@solidjs/web"
import { omit, Show } from "solid-js"

import { divSlot, styledProps } from "@/ui/lib/styled"
import { cn } from "@/ui/lib/utils"

function AppSidebar(props: ComponentProps<"aside">) {
  return (
    <aside
      data-slot="app-sidebar"
      {...styledProps(
        props,
        "relative z-10 flex h-full flex-col gap-4 overflow-hidden",
        "w-[var(--sidebar-rail)] border-r border-border/60 bg-background pt-3 pb-3",
      )}
    />
  )
}

const SIDEBAR_GROUP_CLASS = "flex flex-col gap-0.5 px-3"

const AppSidebarGroup = divSlot("app-sidebar-group", SIDEBAR_GROUP_CLASS)

/** An {@link AppSidebarGroup} exposed as a navigation landmark. */
function AppSidebarNav(props: ComponentProps<"nav">) {
  return (
    <nav
      data-slot="app-sidebar-group"
      {...styledProps(props, SIDEBAR_GROUP_CLASS)}
    />
  )
}

const SIDEBAR_ITEM_CLASS = cn(
  "group/app-sidebar-item relative flex h-9 w-full shrink-0 items-center gap-3 rounded-lg px-3 text-left",
  "text-sm font-medium text-foreground-dim",
  "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
  "not-data-active:not-aria-[current=page]:hover:bg-surface-raised not-data-active:not-aria-[current=page]:hover:text-foreground",
  "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
  // The whole row carries the current page, so the label and its glyph
  // never disagree about which item is active. Links get `data-active` from
  // the router; `aria-current` also covers an `active` set by hand, which
  // the router leaves alone (it rewrites `data-active` on every navigation).
  "data-active:bg-surface-raised data-active:text-foreground",
  "aria-[current=page]:bg-surface-raised aria-[current=page]:text-foreground",
  "[&_svg]:size-[18px] [&_svg]:shrink-0",
)

type AppSidebarItemProps = Omit<JSX.HTMLAttributes<HTMLElement>, "ref"> & {
  /**
   * Renders the item as a link. The router marks the current one with
   * `data-active` and `aria-current`, which the item's styles key off.
   */
  href?: string
  /**
   * Marks the item as the current page by hand: for buttons, or for links
   * whose active state the URL alone doesn't decide.
   */
  active?: boolean
}

/** A sidebar row: a link with `href`, a button otherwise. */
function AppSidebarItem(props: AppSidebarItemProps) {
  const rest = omit(props, "class", "active", "title", "href")
  const shared = () => ({
    "data-slot": "app-sidebar-item",
    title: props.title,
    "aria-label": props.title,
    class: cn(SIDEBAR_ITEM_CLASS, props.class),
  })
  return (
    <Show
      when={props.href}
      fallback={
        <button
          type="button"
          aria-current={props.active ? "page" : undefined}
          data-active={props.active ? "" : undefined}
          {...shared()}
          {...rest}
        />
      }
    >
      {(href) => (
        <a
          href={href()}
          // Left unset otherwise, so the router keeps managing it.
          aria-current={props.active ? "page" : undefined}
          {...shared()}
          {...rest}
        />
      )}
    </Show>
  )
}

/** An item's glyph; it takes the accent for the current page. */
function AppSidebarItemIcon(props: ComponentProps<"span">) {
  return (
    <span
      data-slot="app-sidebar-item-icon"
      {...styledProps(
        props,
        "flex size-5 shrink-0 items-center justify-center",
        "group-data-active/app-sidebar-item:text-accent group-aria-[current=page]/app-sidebar-item:text-accent",
      )}
    />
  )
}

function AppSidebarItemLabel(props: ComponentProps<"span">) {
  return (
    <span
      data-slot="app-sidebar-item-label"
      {...styledProps(props, "min-w-0 flex-1 truncate leading-5")}
    />
  )
}

/** A hairline between groups of items. */
function AppSidebarSeparator(props: ComponentProps<"div">) {
  return (
    <div
      role="separator"
      data-slot="app-sidebar-separator"
      {...styledProps(props, "mx-3 h-px shrink-0 bg-border/70")}
    />
  )
}

export {
  AppSidebar,
  AppSidebarGroup,
  AppSidebarItem,
  AppSidebarItemIcon,
  AppSidebarItemLabel,
  AppSidebarNav,
  AppSidebarSeparator,
}
