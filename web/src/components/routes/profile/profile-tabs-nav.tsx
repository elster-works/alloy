import { useLocation } from "@solidjs/router"
import { For, Show } from "solid-js"

import type { ProfileCounts } from "@/api/schema.gen"
import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { formatCount } from "@/lib/number-format"
import { parseProfilePathname } from "@/lib/profile-path"
import { cn } from "@/ui/lib/utils"

type ProfileTabsNavProps = {
  username: string
  counts?: ProfileCounts
}

type TabSegment = "all" | "games"
type Tab = {
  segment: TabSegment
  label: string
}

// Tabs switch whole views. Clips and screenshots are one view, "Posts",
// narrowed by the same All / Clips / Screenshots control as Library and the
// game pages.
const TABS: ReadonlyArray<Tab> = [
  {
    segment: "all",
    label: t("Posts"),
  },
  {
    segment: "games",
    label: t("Games"),
  },
]

/** The label of the tab that `pathname` shows of this user's profile. */
export function activeProfileTabLabel(
  pathname: string,
  username: string,
): string {
  const active = activeProfileSegment(pathname, username)
  return TABS.find((tab) => tab.segment === active)?.label ?? t("Posts")
}

function activeProfileSegment(pathname: string, username: string): TabSegment {
  const parsed = parseProfilePathname(pathname)
  if (!parsed || parsed.username !== username) return "all"
  return parsed.segment === "games" ? "games" : "all"
}

function tabCount(
  counts: ProfileCounts | undefined,
  segment: TabSegment,
): number | undefined {
  if (!counts) return undefined
  return segment === "games" ? counts.games : counts.clips + counts.screenshots
}

export function ProfileTabsNav(props: ProfileTabsNavProps) {
  const location = useLocation()
  // `/u/:username` with no trailing segment defaults to feed (the index
  // route redirects there, but paint the right active state immediately).
  const active = () => activeProfileSegment(location.pathname, props.username)

  return (
    <nav
      data-slot="tabs-list"
      data-variant="profile"
      class="border-border mb-4 flex w-full gap-6 overflow-x-auto overflow-y-hidden border-b sm:mb-6 sm:gap-8"
      aria-label={t("Profile sections")}
    >
      <For each={TABS} keyed={(tab) => tab.segment}>
        {(tab) => {
          const isActive = () => tab().segment === active()
          const count = () => tabCount(props.counts, tab().segment)
          return (
            <a
              href={`${userProfileHref(props.username)}/${tab().segment}`}
              // The router rewrites `data-active` on every navigation; it
              // leaves an authored `aria-current` alone, which carries the
              // segment-less `/u/:username` case above.
              aria-current={isActive() ? "page" : undefined}
              data-empty={count() === 0 && !isActive() ? "true" : undefined}
              class={cn(
                // Underline tab: plain label, accent underline when active. The
                // -mb-px pulls the active border onto the nav's bottom rule.
                "group relative -mb-px inline-flex h-10 shrink-0 items-center gap-1.5 border-b-2 px-0.5",
                "border-transparent text-sm font-medium whitespace-nowrap text-foreground-muted",
                "transition-[color,border-color] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                "outline-none hover:text-foreground",
                "focus-visible:text-foreground",
                "data-active:border-accent data-active:text-foreground",
                "aria-[current=page]:border-accent aria-[current=page]:text-foreground",
                // A section with nothing in it stays reachable but recedes.
                "data-empty:text-foreground-faint",
              )}
            >
              {tab().label}
              <Show when={count() !== undefined}>
                <span class="text-foreground-faint group-data-active:text-foreground-dim group-aria-[current=page]:text-foreground-dim text-sm font-medium tabular-nums">
                  {formatCount(count() ?? 0)}
                </span>
              </Show>
            </a>
          )
        }}
      </For>
    </nav>
  )
}
