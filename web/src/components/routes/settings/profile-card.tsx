import { createEffect, createMemo, onFlush, Show } from "solid-js"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { PROFILE_BANNER_ASPECT_CLASS } from "@/lib/banner-layout"
import { errorMessage } from "@/lib/error-message"
import { createForm } from "@/lib/form"
import { validateDisplayName, validateUsername } from "@/lib/form-validators"
import { oidcUsernameNote } from "@/lib/oidc-managed"
import {
  normalizeProfileIdentity,
  type ProfileIdentity,
  profileIdentityPatch,
} from "@/lib/profile-identity"
import { refreshAfterWrite } from "@/lib/refresh-after-write"
import { setCurrentUser } from "@/lib/session"
import { displayName, userAvatar, UserBanner } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import { Callout } from "@/ui/components/callout"
import { Section, SectionContent } from "@/ui/components/section"
import { CircleAlertIcon, ImageIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { EditZone, MediaEditOverlay } from "./profile-media-controls"
import { ProfileTextField } from "./profile-text-field"
import { useSettingsSaveBar } from "./settings-save-context"
import { useProfileMedia } from "./use-profile-media"

type ProfileCardProps = {
  userId: string
  initialUsername: string
  initialDisplayName: string
  image: string
  banner: string
  /** Set by the OIDC provider on sign-in, so shown read-only. */
  usernameManaged: boolean
  providerName: string | null
}

/** Hover overlay for the banner and avatar zones: a shade and what a click does. */
function EditOverlay(props: { label: string }) {
  return (
    <MediaEditOverlay>
      <span class="text-xs font-semibold text-white">{props.label}</span>
    </MediaEditOverlay>
  )
}

function BannerEditOverlay() {
  return (
    <>
      {/* Fades into the card like the profile page's banner. */}
      <span
        aria-hidden="true"
        class="from-surface-sunken via-surface-sunken/35 pointer-events-none absolute inset-x-0 bottom-0 h-2/3 bg-gradient-to-t to-transparent"
      />
      <EditOverlay label={t("Edit banner")} />
    </>
  )
}

export function ProfileCard(props: ProfileCardProps) {
  const media = useProfileMedia({
    image: () => props.image,
    banner: () => props.banner,
  })
  const initialIdentity = createMemo<ProfileIdentity>(() => ({
    username: props.initialUsername,
    displayName: props.initialDisplayName,
  }))
  const form = createForm<ProfileIdentity>({
    // Filled from the props by the effect below, which also adopts the
    // refreshed session values after a save.
    defaultValues: { username: "", displayName: "" },
    validators: {
      displayName: { onChange: validateDisplayName },
      // The provider picked a managed username; nothing here can make it
      // invalid.
      username: {
        onChange: (value) =>
          props.usernameManaged ? undefined : validateUsername(value),
      },
    },
    onSubmit: async (values, formApi) => {
      const patch = profileIdentityPatch(values, initialIdentity())
      if (Object.keys(patch).length === 0) return

      let user
      try {
        user = await api.updateMe({ body: patch })
      } catch (cause) {
        throw new Error(errorMessage(cause, t("Couldn't save")), { cause })
      }
      // Adopt the saved (trimmed) values and clear the touched state.
      formApi.reset({
        username: user.username,
        displayName: user.displayName ?? "",
      })
      setCurrentUser(user)
      void refreshAfterWrite("profile", media.refreshProfile)
    },
  })

  // Follows the props while the form holds no edits of its own, so a saved
  // or refreshed identity shows without flashing back to the old one.
  createEffect(
    () => ({ identity: initialIdentity(), dirty: form.isDirty() }),
    (next, previous) => {
      if (previous && previous.identity === next.identity) return
      if (previous && next.dirty) return
      // The reset reads the form's store, so it runs after this flush rather
      // than inside the effect.
      onFlush(() => form.reset(next.identity))
    },
  )

  // Media (avatar, banner) applies as soon as it uploads; only the identity
  // fields go through the dialog's unified save bar.
  const save = useSettingsSaveBar(() => form, {
    dirty: () =>
      Object.keys(profileIdentityPatch(form.values, initialIdentity())).length >
      0,
  })

  const normalizedIdentity = createMemo(() =>
    normalizeProfileIdentity(form.values),
  )
  const identityUser = createMemo(() => ({
    id: props.userId,
    username: normalizedIdentity().username || null,
    displayName: normalizedIdentity().displayName || null,
    image: media.profileImage() || null,
  }))
  const previewName = createMemo(() => displayName(identityUser()))
  const avatar = createMemo(() => userAvatar(identityUser()))
  const bannerUser = createMemo(() => ({
    id: props.userId,
    image: media.profileImage() || null,
    banner: media.profileBanner() || null,
  }))

  return (
    <>
      {media.inputs()}

      <form
        onSubmit={(e) => {
          e.preventDefault()
          e.stopPropagation()
          // Enter saves through the save bar, like its Save button, so a
          // rejection shows there instead of failing silently.
          void save.saveAll()
        }}
      >
        {/* Two text inputs need a submit button for Enter. The visible save
            bar is outside the form. */}
        <button type="submit" hidden disabled={!save.dirty()}>
          {t("Save changes")}
        </button>
        <Section>
          <SectionContent class="flex flex-col gap-6 py-0">
            {/* Live profile preview — a miniature of the real profile header.
                Click the banner or avatar to change or remove it. */}
            <div>
              <div class="bg-surface-sunken ring-border/60 relative overflow-hidden rounded-lg ring-1">
                {/* Full-width banner */}
                <EditZone
                  media={media}
                  kind="banner"
                  hasImage={media.hasBanner()}
                  class={cn(
                    "relative block w-full",
                    PROFILE_BANNER_ASPECT_CLASS,
                  )}
                  overlay={<BannerEditOverlay />}
                >
                  <Show
                    when={media.hasBanner()}
                    fallback={
                      // Fades out on hover so it doesn't collide with the
                      // hover label.
                      <span class="text-foreground-faint absolute inset-0 flex items-center justify-center gap-1.5 text-xs opacity-100 transition-opacity group-hover:opacity-0">
                        <ImageIcon class="size-4" />
                        {t("Add banner")}
                      </span>
                    }
                  >
                    <UserBanner user={bannerUser()} />
                  </Show>
                </EditZone>

                {/* Identity bar — avatar straddles the banner seam above */}
                <div class="relative flex items-end gap-3 px-3 pb-3 sm:gap-4 sm:px-4">
                  <EditZone
                    media={media}
                    kind="avatar"
                    hasImage={!!avatar().src}
                    class="ring-background relative -mt-8 inline-flex size-16 shrink-0 overflow-hidden rounded-full ring-[3px] sm:-mt-12 sm:size-24 sm:ring-4"
                    overlay={<EditOverlay label={t("Edit avatar")} />}
                  >
                    <TintedAvatar
                      avatar={avatar()}
                      alt={previewName()}
                      size="2xl"
                      class="!size-full"
                      priority
                    />
                  </EditZone>
                  <div class="min-w-0 flex-1 pb-0.5 pl-1.5">
                    <div class="text-foreground truncate text-base font-semibold sm:text-lg">
                      {previewName()}
                    </div>
                    <Show when={normalizedIdentity().displayName}>
                      <div class="text-foreground-faint truncate text-xs">
                        {normalizedIdentity().username}
                      </div>
                    </Show>
                  </div>
                </div>
              </div>
            </div>

            <Show when={media.error()}>
              {(message) => (
                <Callout tone="destructive" class="text-xs">
                  <CircleAlertIcon />
                  <span>{message()}</span>
                </Callout>
              )}
            </Show>

            {/* The two names sit side by side, under the preview they
                feed, instead of a narrow column with the panel empty
                beside it. */}
            <div class="grid gap-6 sm:grid-cols-2">
              <ProfileTextField
                form={form}
                name="displayName"
                label={t("Display name")}
                autoComplete="nickname"
                placeholder={t("Optional")}
              />
              <ProfileTextField
                form={form}
                name="username"
                label={t("Username")}
                autoComplete="username"
                required
                disabled={props.usernameManaged}
                description={
                  props.usernameManaged
                    ? oidcUsernameNote(props.providerName)
                    : t("Your profile lives at /u/{username}.", {
                        username: props.initialUsername,
                      })
                }
              />
            </div>
          </SectionContent>
        </Section>
      </form>
    </>
  )
}
