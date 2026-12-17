import { useLocation } from "@solidjs/router"
import { createMemo, lazy, Loading, Show } from "solid-js"

import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { currentUser } from "@/lib/session"
import { useOpenSettings } from "@/lib/use-open-settings"
import { userChipData } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import { LogInIcon, SettingsIcon } from "@/ui/icons"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

const MobileUserDrawer = lazy(() => import("./mobile-user-drawer"))

/**
 * The signed-in user's labels. The chip name already resolves display name →
 * handle, so the account row and sheet show a single label and add the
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

/**
 * The phone header's account entry point: the avatar opens a bottom sheet
 * within thumb reach. Wide layouts keep the account row at the foot of the
 * sidebar instead. Signed-out sessions render a sign-in link in the same slot.
 */
export function UserMenu(props: { class?: string }) {
  const account = useAccountLabels()
  const isMobile = useIsMobile()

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
      {(labels) => (
        <Show when={isMobile()}>
          <Loading fallback={null}>
            <MobileUserDrawer
              chip={labels().chip}
              handle={labels().handle}
              secondaryLabel={labels().secondaryLabel}
              triggerLabel={t("Open account menu for {name}", {
                name: labels().chip.name,
              })}
              triggerClass={cn(
                "flex size-9 shrink-0 items-center rounded-full",
                "hover:brightness-110",
                "transition-[filter] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
                props.class,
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
      )}
    </Show>
  )
}

/**
 * The sidebar's account row: avatar, name and handle at the foot of the
 * navigation. The row opens your profile and the gear beside it opens
 * settings, which also holds sign-out.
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
        const href = () => userProfileHref(labels().handle)
        // The row lights up like a nav row anywhere on your own profile.
        const onOwnProfile = () => {
          const pathname = location.pathname
          return pathname === href() || pathname.startsWith(`${href()}/`)
        }

        return (
          // The whole row lights up on your own profile, gear included, so it
          // matches the width of the nav rows above.
          <div
            data-active={onOwnProfile() ? "" : undefined}
            class="data-active:bg-surface-raised flex items-center gap-1 rounded-lg"
          >
            <a
              href={href()}
              aria-current={onOwnProfile() ? "page" : undefined}
              class={cn(
                "flex h-12 min-w-0 flex-1 items-center gap-3 rounded-lg px-2 text-left",
                "hover:bg-surface-raised",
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
            </a>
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
