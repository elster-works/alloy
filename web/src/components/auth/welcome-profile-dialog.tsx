import type { JSX } from "@solidjs/web"
import { createMemo, Show } from "solid-js"

import type { AuthUser } from "@/api/schema.gen"
import { MediaEditOverlay } from "@/components/routes/settings/profile-media-controls"
import { useProfileMedia } from "@/components/routes/settings/use-profile-media"
import { t } from "@/i18n"
import { PROFILE_BANNER_ASPECT_CLASS } from "@/lib/banner-layout"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import { displayName, userAvatar, userImageSrc } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import { Button } from "@/ui/components/button"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/ui/components/dialog"
import { CameraIcon, ImageIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

interface WelcomeProfileDialogProps {
  open: boolean
  onClose: () => void
}

export function WelcomeProfileDialog(props: WelcomeProfileDialogProps) {
  // Stay mounted once opened so the dialog can animate out after the URL
  // flag clears.
  const mounted = createMemo<boolean>((was) => was === true || props.open)

  return (
    <Show when={mounted() && currentUser()}>
      {(user) => (
        <WelcomeProfileDialogContent
          user={user()}
          open={props.open}
          onClose={props.onClose}
        />
      )}
    </Show>
  )
}

function WelcomeProfileDialogContent(props: {
  user: AuthUser
  open: boolean
  onClose: () => void
}) {
  const media = useProfileMedia({
    image: () => props.user.image ?? "",
    banner: () => props.user.banner ?? "",
  })
  // The avatar the dialog opened with: the provenance caption must only
  // describe the synced provider avatar, never one the user picked here. Only
  // an SSO sign-up starts with an avatar; a passkey one starts with none.
  const initialImage = createMemo<string>(
    (first) => first ?? props.user.image ?? "",
  )

  const avatar = () =>
    userAvatar({ ...props.user, image: media.profileImage() || null })
  const bannerSrc = () => userImageSrc(media.profileBanner())
  const previewName = () => displayName(props.user)
  const providerCaption = () => {
    const synced =
      initialImage() !== "" && media.profileImage() === initialImage()
    if (!synced) return null
    const providerName = publicConfig().oidc?.displayName
    return providerName
      ? t("Avatar imported from {provider}", { provider: providerName })
      : t("Avatar imported from your sign-in provider")
  }

  return (
    <>
      {media.inputs()}

      <Dialog
        open={props.open}
        onOpenChange={(next) => {
          if (!next) props.onClose()
        }}
      >
        <DialogContent
          // Focus the popup itself on open instead of the first control, so
          // the banner button doesn't show a stray focus ring when the dialog
          // appears.
          initialFocus="content"
          variant="secondary"
          class="max-w-[520px]"
        >
          <DialogHeader>
            <DialogTitle>{t("Set up your profile")}</DialogTitle>
            <DialogDescription>
              {t("Add an avatar and banner so people recognize you.")}
            </DialogDescription>
          </DialogHeader>
          <DialogBody class="flex flex-col gap-5">
            <div class="bg-surface-sunken ring-border/60 overflow-hidden rounded-xl ring-1">
              <ProfileMediaButton
                ariaLabel={t("Add or replace banner")}
                disabled={media.uploading()}
                class={cn(
                  "relative block w-full overflow-hidden",
                  PROFILE_BANNER_ASPECT_CLASS,
                )}
                onClick={() => media.openFilePicker("banner")}
              >
                <Show
                  when={bannerSrc()}
                  fallback={
                    <span class="text-foreground-faint absolute inset-0 flex items-center justify-center gap-2 text-sm opacity-100 transition-opacity group-hover:opacity-0">
                      <ImageIcon class="size-4" />
                      {t("Add banner")}
                    </span>
                  }
                >
                  {(src) => (
                    <img
                      src={src()}
                      alt=""
                      class="size-full object-cover"
                      draggable={false}
                    />
                  )}
                </Show>
                <MediaEditOverlay>
                  <CameraIcon class="size-4 text-white" />
                </MediaEditOverlay>
              </ProfileMediaButton>

              <div class="relative flex items-end gap-3 px-4 pb-4">
                <ProfileMediaButton
                  ariaLabel={t("Add or replace avatar")}
                  disabled={media.uploading()}
                  class="ring-background relative -mt-10 inline-flex size-20 shrink-0 overflow-hidden rounded-full ring-4"
                  onClick={() => media.openFilePicker("avatar")}
                >
                  <TintedAvatar
                    avatar={avatar()}
                    alt={previewName()}
                    size="2xl"
                    class="!size-full"
                  />
                  <MediaEditOverlay>
                    <CameraIcon class="size-4 text-white" />
                  </MediaEditOverlay>
                </ProfileMediaButton>
                <div class="min-w-0 flex-1 pb-1">
                  <div class="text-foreground truncate text-base font-semibold">
                    {previewName()}
                  </div>
                  <p class="text-foreground-faint mt-1 text-sm">
                    {providerCaption() ??
                      t("Click the avatar or banner to add media.")}
                  </p>
                </div>
              </div>
            </div>
          </DialogBody>
          <DialogFooter>
            <Button
              onClick={() => props.onClose()}
              disabled={media.uploading()}
            >
              {t("Done")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}

function ProfileMediaButton(props: {
  ariaLabel: string
  class: string
  children: JSX.Element
  disabled: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      disabled={props.disabled}
      aria-label={props.ariaLabel}
      onClick={() => props.onClick()}
      class={cn(
        "group focus-visible:outline-accent focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed disabled:opacity-70",
        props.class,
      )}
    >
      {props.children}
    </button>
  )
}
