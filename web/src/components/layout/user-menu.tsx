import { useNavigate } from "@solidjs/router"
import { createMemo, lazy, Loading, Show } from "solid-js"

import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { useSignOut } from "@/lib/auth-flow"
import { currentUser } from "@/lib/session"
import { useOpenSettings } from "@/lib/use-open-settings"
import { userChipData } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/ui/components/dropdown-menu"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import {
  ChevronDownIcon,
  LogInIcon,
  LogOutIcon,
  SettingsIcon,
  UserIcon,
} from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

const MobileUserDrawer = lazy(() => import("./mobile-user-drawer"))

/**
 * The signed-in user's labels. The chip name already resolves display name →
 * handle, so the menu and sheet show a single label and add the
 * @handle only when it differs.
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

export function UserMenu() {
  const account = useAccountLabels()
  const isMobile = useIsMobile()
  const openSettings = useOpenSettings()
  const navigate = useNavigate()
  const signOut = useSignOut()

  return (
    <Show
      when={account()}
      fallback={
        <a href="/login" class={buttonVariants({ variant: "ghost" })}>
          <LogInIcon />
          {t("Sign in")}
        </a>
      }
    >
      {(labels) => {
        const triggerLabel = () =>
          t("Open account menu for {name}", { name: labels().chip.name })
        return (
          <Show
            when={isMobile()}
            fallback={
              <DropdownMenu>
                <DropdownMenuTrigger
                  aria-label={triggerLabel()}
                  class="group focus-visible:ring-ring focus-visible:ring-offset-background flex items-center gap-1.5 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-offset-2"
                >
                  <TintedAvatar avatar={labels().chip.avatar} size="nav" />
                  <ChevronDownIcon class="text-foreground-muted group-hover:text-foreground size-4 group-data-open:rotate-180" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" sideOffset={10} class="w-56">
                  <div class="px-3 py-2">
                    <div class="truncate text-sm font-semibold">
                      {labels().chip.name}
                    </div>
                    <Show when={labels().secondaryLabel}>
                      {(handle) => (
                        <div class="text-foreground-muted truncate text-xs">
                          @{handle()}
                        </div>
                      )}
                    </Show>
                  </div>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    onSelect={() => navigate(userProfileHref(labels().handle))}
                  >
                    <UserIcon />
                    {t("Profile")}
                  </DropdownMenuItem>
                  <DropdownMenuItem onSelect={() => openSettings()}>
                    <SettingsIcon />
                    {t("Settings")}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onSelect={() => void signOut()}
                  >
                    <LogOutIcon />
                    {t("Sign out")}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            }
          >
            <Loading fallback={null}>
              <MobileUserDrawer
                chip={labels().chip}
                handle={labels().handle}
                secondaryLabel={labels().secondaryLabel}
                triggerLabel={triggerLabel()}
                triggerClass={cn(
                  "flex size-9 shrink-0 items-center rounded-full",
                  "hover:brightness-110",
                  "transition-[filter] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                  "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
                )}
                triggerContent={
                  <TintedAvatar
                    avatar={labels().chip.avatar}
                    size="nav"
                    class="shrink-0"
                  />
                }
              />
            </Loading>
          </Show>
        )
      }}
    </Show>
  )
}
