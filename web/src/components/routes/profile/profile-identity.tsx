import { createMemo, Show } from "solid-js"

import type { ProfileViewer, UserProfile } from "@/api/schema.gen"
import { ProfileActions } from "@/components/profile/profile-actions"
import { t } from "@/i18n"
import { PROFILE_PAGE_BANNER_HEIGHT_CLASS } from "@/lib/banner-layout"
import { formatMonthYear } from "@/lib/date-format"
import { userAvatar, UserBanner } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import { cn } from "@/ui/lib/utils"

type ProfileIdentityProps = {
  profile: UserProfile
  viewer: ProfileViewer | null | undefined
  onViewerChange: (viewer: ProfileViewer) => void
}

export function ProfileIdentity(props: ProfileIdentityProps) {
  const avatar = createMemo(() => userAvatar(props.profile.user))
  // Your own profile carries no button: Settings is one click away in the
  // sidebar.
  const actionViewer = createMemo(() => {
    const viewer = props.viewer
    if (!viewer || viewer.isSelf || !viewer.isBlocked || viewer.isBlockedBy) {
      return null
    }
    return viewer
  })

  return (
    <div class="flex w-full flex-col">
      {/* Full-width banner */}
      <section
        class={cn(
          "relative w-full overflow-hidden",
          PROFILE_PAGE_BANNER_HEIGHT_CLASS,
        )}
      >
        <UserBanner user={props.profile.user} fit="contain" />
        {/* A light shade under the header, so bright artwork doesn't glare
            against the chrome above it. */}
        <div
          aria-hidden="true"
          class="from-background/70 pointer-events-none absolute inset-x-0 top-0 h-1/4 max-h-16 bg-gradient-to-b to-transparent"
        />
        {/* Fades the banner into the page so bright artwork doesn't end in
            a hard edge under the avatar. */}
        <div
          aria-hidden="true"
          class="from-background via-background/20 pointer-events-none absolute inset-x-0 bottom-0 h-1/3 max-h-24 bg-gradient-to-t to-transparent"
        />
      </section>

      {/* Profile info bar */}
      <div class="px-[var(--app-content-padding)] pb-3 sm:pb-4">
        <div class="flex items-end gap-3 sm:gap-4">
          {/* Avatar — overlaps the banner above */}
          <TintedAvatar
            avatar={avatar()}
            alt={props.profile.user.username}
            priority
            size="2xl"
            class={cn(
              "ring-background !size-16 shrink-0 ring-[3px]",
              // A hairline past the cutout ring, so the half below the banner
              // keeps an edge on the page.
              "outline-1 outline-offset-[3px] outline-white/12 outline-solid sm:outline-offset-4",
              "sm:!size-24 sm:ring-4",
              "-mt-8 sm:-mt-12",
            )}
          />

          {/* Profile identity. The action lines up with the name, not with
              the name and join date together. */}
          <div class="flex min-w-0 flex-1 items-start justify-between gap-3 sm:pb-1">
            <div class="min-w-0">
              <h1 class="font-display text-foreground truncate text-lg sm:text-2xl">
                {props.profile.user.username}
              </h1>
              {/* The tabs below already count clips and screenshots, so this
                  line says something they don't. */}
              <p class="text-foreground-dim text-sm">
                {t("Joined {date}", {
                  date: formatMonthYear(props.profile.user.createdAt),
                })}
              </p>
            </div>

            <Show when={actionViewer()}>
              {(viewer) => (
                <div class="shrink-0">
                  <ProfileActions
                    targetHandle={props.profile.user.username}
                    viewer={viewer()}
                    onChange={props.onViewerChange}
                  />
                </div>
              )}
            </Show>
          </div>
        </div>
      </div>
    </div>
  )
}
