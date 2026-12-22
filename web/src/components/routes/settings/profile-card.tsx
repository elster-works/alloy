import { createEffect, createMemo, onFlush, Show } from "solid-js"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { PROFILE_BANNER_ASPECT_CLASS } from "@/lib/banner-layout"
import { copyTextToClipboard } from "@/lib/clipboard"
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
import { useActionFeedback } from "@/lib/use-action-feedback"
import { displayName, userAvatar, UserBanner } from "@/lib/user-display"
import { PersonAvatar } from "@/ui/components/avatar"
import { Callout } from "@/ui/components/callout"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { CameraIcon, CircleAlertIcon, ImageIcon, LinkIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { EditZone } from "./profile-media-controls"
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

function ProfileLink(props: { username: string }) {
  const copy = useActionFeedback()
  const path = () => userProfileHref(props.username)
  async function copyLink() {
    await copy.run(async () => {
      if (
        !(await copyTextToClipboard(
          new URL(path(), window.location.origin).href,
        ))
      ) {
        throw new Error(t("Couldn't copy link"))
      }
    }, t("Couldn't copy link"))
  }
  return (
    <div class="border-border flex items-center justify-between gap-3 border-t px-4 py-3">
      <span class="text-foreground-dim truncate text-sm select-all">
        {path()}
      </span>
      <FeedbackButton
        type="button"
        size="sm"
        variant="secondary"
        state={copy.feedback().state}
        pendingLabel={t("Copying…")}
        successLabel={t("Copied")}
        errorLabel={t("Try again")}
        title={copy.feedback().message}
        onClick={() => void copyLink()}
      >
        <LinkIcon />
        {t("Copy link")}
      </FeedbackButton>
    </div>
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
        <div class="grid items-start gap-7 @xl/panel:grid-cols-[1fr_1.08fr] @xl/panel:gap-6 @3xl/panel:gap-10">
          <div class="min-w-0 @xl/panel:order-last">
            <h3 class="mb-3 text-lg font-semibold tracking-tight">
              {t("Profile preview")}
            </h3>
            <div class="border-border bg-surface overflow-hidden rounded-xl border">
              <EditZone
                media={media}
                kind="banner"
                hasImage={media.hasBanner()}
                class={cn("relative block w-full", PROFILE_BANNER_ASPECT_CLASS)}
                overlay={
                  <span class="absolute top-2.5 right-2.5 inline-flex items-center gap-1.5 rounded-lg bg-black/65 px-2.5 py-1.5 text-xs font-medium text-white transition-colors group-hover:bg-black/85">
                    <ImageIcon class="size-3.5" />
                    {media.hasBanner() ? t("Edit banner") : t("Add banner")}
                  </span>
                }
              >
                <UserBanner user={bannerUser()} />
              </EditZone>
              <div class="relative px-5 pb-5">
                <EditZone
                  media={media}
                  kind="avatar"
                  hasImage={!!avatar().src}
                  class="ring-surface relative -mt-9 inline-flex size-20 rounded-full ring-4"
                  overlay={
                    <span class="bg-input ring-surface group-hover:bg-accent group-hover:text-accent-foreground absolute right-0 bottom-0 grid size-7 place-items-center rounded-full ring-2 transition-colors">
                      <CameraIcon class="size-4" />
                      <span class="sr-only">{t("Edit avatar")}</span>
                    </span>
                  }
                >
                  <PersonAvatar
                    avatar={avatar()}
                    alt=""
                    size="2xl"
                    class="!size-full"
                    priority
                  />
                </EditZone>
                <div class="mt-3 truncate text-xl font-semibold tracking-tight">
                  {previewName()}
                </div>
                <div class="text-foreground-dim mt-1 truncate text-base">
                  @{normalizedIdentity().username}
                </div>
              </div>
              <ProfileLink username={props.initialUsername} />
            </div>
            <p class="text-foreground-dim mt-3 text-sm leading-5">
              {t("Avatar and banner changes are saved immediately.")}
            </p>
            <Show when={media.error()}>
              {(message) => (
                <Callout tone="destructive" class="text-xs">
                  <CircleAlertIcon />
                  <span>{message()}</span>
                </Callout>
              )}
            </Show>
          </div>
          <div class="min-w-0">
            <h3 class="mb-3 text-lg font-semibold tracking-tight">
              {t("Identity")}
            </h3>
            <div class="flex flex-col gap-5">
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
                        username:
                          normalizedIdentity().username ||
                          props.initialUsername,
                      })
                }
              />
            </div>
          </div>
        </div>
      </form>
    </>
  )
}
