import { useLocation } from "@solidjs/router"
import { createMemo, createSignal, Show } from "solid-js"

import {
  mobileDrawerContentClass,
  MobileDrawerHandle,
} from "@/components/app/mobile-drawer-surface"
import { t } from "@/i18n"
import { currentUser } from "@/lib/session"
import { useOpenSettings } from "@/lib/use-open-settings"
import { userChipData } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import {
  Drawer,
  DrawerContent,
  DrawerTitle,
  DrawerTrigger,
} from "@/ui/components/drawer"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import { ChevronDownIcon, LogInIcon, SettingsIcon } from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

import { AccountMenuItems, AccountSheetItems } from "./account-menu"

/** The shell's fixed point under the header's right end (see `AppShell`). */
const topRightAppCornerAnchor = () =>
  document.querySelector<HTMLElement>('[data-slot="app-top-right-anchor"]')

/**
 * The signed-in user's labels. The chip name already resolves display name →
 * handle, so the menu header shows a single label and adds the @handle only
 * when it differs.
 */
function useAccountLabels() {
  return createMemo(() => {
    const user = currentUser()
    if (!user) return null
    const chip = userChipData(user)
    const handle = user.username
    return {
      chip,
      handle,
      secondaryLabel: handle && handle !== chip.name ? handle : null,
    }
  })
}

/**
 * Header account entry point. Signed-out sessions render a sign-in link in the
 * same slot.
 */
export function UserMenu(props: { class?: string }) {
  const account = useAccountLabels()
  const isMobile = useIsMobile()
  const [sheetOpen, setSheetOpen] = createSignal(false)

  return (
    <Show
      when={account()}
      fallback={
        <a
          href="/login"
          class={buttonVariants({ variant: "ghost", class: props.class })}
        >
          <LogInIcon />
          {t("Sign in")}
        </a>
      }
    >
      {(labels) => {
        const triggerClass = () =>
          cn(
            "flex h-9 max-w-48 shrink-0 items-center gap-2 rounded-full py-0.5 pr-2 pl-0.5 max-md:size-9 max-md:p-0",
            "hover:brightness-110",
            "transition-[filter] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
            props.class,
          )
        const triggerLabel = () =>
          t("Open account menu for {name}", { name: labels().chip.name })
        const triggerContent = () => (
          <>
            <TintedAvatar
              avatar={labels().chip.avatar}
              size="nav"
              class="shrink-0"
            />
            <span class="min-w-0 truncate text-sm font-medium max-md:hidden">
              {labels().chip.name}
            </span>
            <ChevronDownIcon
              aria-hidden="true"
              class="text-foreground-faint size-4 shrink-0 max-md:hidden"
            />
          </>
        )

        return (
          <Show
            when={isMobile()}
            fallback={
              <DropdownMenu>
                <DropdownMenuTrigger
                  aria-label={triggerLabel()}
                  class={triggerClass()}
                >
                  {triggerContent()}
                </DropdownMenuTrigger>
                <DropdownMenuContent
                  anchor={topRightAppCornerAnchor}
                  align="end"
                  side="bottom"
                  sideOffset={0}
                  class="text-foreground min-w-[220px]"
                >
                  <div class="flex flex-col gap-0.5 px-3 py-2">
                    <span class="text-foreground truncate text-sm font-semibold">
                      {labels().chip.name}
                    </span>
                    <Show when={labels().secondaryLabel}>
                      {(secondary) => (
                        <span class="text-foreground-faint truncate text-xs">
                          @{secondary()}
                        </span>
                      )}
                    </Show>
                  </div>
                  <DropdownMenuSeparator />
                  <AccountMenuItems handle={labels().handle} />
                </DropdownMenuContent>
              </DropdownMenu>
            }
          >
            {/* A bottom sheet within thumb reach, like the clip actions sheet,
                rather than a small menu pinned to the top corner. */}
            <Drawer open={sheetOpen()} onOpenChange={setSheetOpen}>
              <DrawerTrigger aria-label={triggerLabel()} class={triggerClass()}>
                {triggerContent()}
              </DrawerTrigger>
              <DrawerContent class={mobileDrawerContentClass}>
                <MobileDrawerHandle />
                <div class="flex items-center gap-3 px-5 pt-3 pb-3">
                  <TintedAvatar
                    avatar={labels().chip.avatar}
                    size="lg"
                    class="!size-10 shrink-0"
                  />
                  <div class="flex min-w-0 flex-col">
                    <DrawerTitle class="truncate text-base">
                      {labels().chip.name}
                    </DrawerTitle>
                    <Show when={labels().secondaryLabel}>
                      {(secondary) => (
                        <span class="text-foreground-dim truncate text-sm">
                          @{secondary()}
                        </span>
                      )}
                    </Show>
                  </div>
                </div>
                <div class="flex flex-col px-2 pb-[max(1rem,env(safe-area-inset-bottom))]">
                  <AccountSheetItems
                    handle={labels().handle}
                    onClose={() => setSheetOpen(false)}
                  />
                </div>
              </DrawerContent>
            </Drawer>
          </Show>
        )
      }}
    </Show>
  )
}

/**
 * The sidebar's account row: avatar, name and handle at the foot of the
 * navigation, with the account menu opening upwards from it.
 */
export function SidebarUserMenu() {
  const account = useAccountLabels()
  const openSettings = useOpenSettings()
  const location = useLocation()

  return (
    <Show
      when={account()}
      fallback={
        <a
          href="/login"
          class={buttonVariants({ variant: "secondary", class: "w-full" })}
        >
          <LogInIcon />
          {t("Sign in")}
        </a>
      }
    >
      {(labels) => {
        // The account row stands in for a profile link, so it lights up like
        // a nav row while you are on your own profile.
        const onOwnProfile = () => {
          const handle = labels().handle
          const pathname = location.pathname
          return (
            pathname === `/u/${handle}` || pathname.startsWith(`/u/${handle}/`)
          )
        }

        return (
          // The whole row lights up on your own profile, gear included, so it
          // matches the width of the nav rows above.
          <div
            data-active={onOwnProfile() ? "" : undefined}
            class="data-active:bg-surface-raised flex items-center gap-1 rounded-lg"
          >
            <DropdownMenu>
              <DropdownMenuTrigger
                aria-label={t("Open account menu for {name}", {
                  name: labels().chip.name,
                })}
                class={cn(
                  "flex h-12 min-w-0 flex-1 items-center gap-3 rounded-lg px-2 text-left",
                  "hover:bg-surface-raised data-open:bg-surface-raised",
                  "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                  "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
                )}
              >
                <TintedAvatar
                  avatar={labels().chip.avatar}
                  size="nav"
                  // An accent ring stands in for the nav rows' accent glyph.
                  class={cn(
                    "shrink-0",
                    onOwnProfile() &&
                      "ring-accent ring-offset-surface-raised ring-2 ring-offset-2",
                  )}
                />
                <span class="flex min-w-0 flex-1 flex-col">
                  <span class="text-foreground truncate text-sm leading-5 font-semibold">
                    {labels().chip.name}
                  </span>
                  <Show when={labels().secondaryLabel}>
                    {(secondary) => (
                      <span class="text-foreground-faint truncate text-xs leading-4">
                        @{secondary()}
                      </span>
                    )}
                  </Show>
                </span>
              </DropdownMenuTrigger>
              <DropdownMenuContent
                side="top"
                align="start"
                sideOffset={8}
                class="text-foreground w-(--anchor-width) min-w-[200px]"
              >
                <AccountMenuItems handle={labels().handle} />
              </DropdownMenuContent>
            </DropdownMenu>
            {/* Settings gets its own door, so nobody has to guess it lives in
                the account menu. */}
            <button
              type="button"
              aria-label={t("Settings")}
              title={t("Settings")}
              onClick={() => openSettings()}
              class={cn(
                "text-foreground-dim grid size-10 shrink-0 place-items-center rounded-lg",
                "hover:bg-surface-raised hover:text-foreground",
                "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
              )}
            >
              <SettingsIcon class="size-[18px]" />
            </button>
          </div>
        )
      }}
    </Show>
  )
}
