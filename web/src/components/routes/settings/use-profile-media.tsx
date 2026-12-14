import { type Accessor, createSignal } from "solid-js"

import { api } from "@/api/client"
import { ImageCropDialog } from "@/components/media/image-crop-dialog"
import { createImagePicker } from "@/components/media/image-file-picker"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { refreshAfterWrite } from "@/lib/refresh-after-write"
import { retryRateLimited } from "@/lib/retry-rate-limited"
import { currentUser, loadSession, setCurrentUser } from "@/lib/session"
import { userImageSrc } from "@/lib/user-display"
import { invalidateProfileIdentityCaches } from "@/lib/user-queries"

export type MediaKind = "avatar" | "banner"

type ProfileMediaInput = {
  image: Accessor<string>
  banner: Accessor<string>
}

/**
 * Re-reads the session and every cached read that shows the user's name or
 * pictures (profiles, clip cards, feeds).
 */
async function refreshProfile(): Promise<void> {
  await loadSession()
  invalidateProfileIdentityCaches()
}

/** Puts a saved picture into the session user, so the app shows it at once. */
function applyToSession(mode: MediaKind, src: string | null): void {
  const user = currentUser()
  if (!user) return
  setCurrentUser(
    mode === "avatar" ? { ...user, image: src } : { ...user, banner: src },
  )
}

async function writeMedia(
  mode: MediaKind,
  blob?: Blob,
): Promise<string | null> {
  if (blob) {
    const user = await retryRateLimited(() =>
      mode === "avatar"
        ? api.putMyAvatar({ body: blob })
        : api.putMyBanner({ body: blob }),
    )
    return mode === "avatar" ? user.image : user.banner
  }
  if (mode === "avatar") await api.deleteMyAvatar()
  else await api.deleteMyBanner()
  return null
}

export function useProfileMedia(input: ProfileMediaInput) {
  // The shown avatar and banner: the inputs, overridden by a write's result
  // until the inputs change. The result is the only truth if the refresh
  // after a write fails, so the override survives until then.
  const [image, setImage] = createSignal(() => input.image())
  const [banner, setBanner] = createSignal(() => input.banner())
  // The mode outlives the file, so the dialog keeps its title while it
  // animates closed.
  const [cropFile, setCropFile] = createSignal<File | null>(null)
  const [cropMode, setCropMode] = createSignal<MediaKind>("avatar")
  const [uploading, setUploading] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)
  const { fileInput, openFilePicker } = createImagePicker<MediaKind>(
    (file, mode) => {
      setCropMode(mode)
      setCropFile(file)
    },
  )

  /** Rejects when the write fails, after recording the failure. */
  async function change(mode: MediaKind, blob?: Blob): Promise<void> {
    if (uploading()) return
    setUploading(true)
    setError(null)
    try {
      const src = await writeMedia(mode, blob)
      if (mode === "avatar") setImage(src ?? "")
      else setBanner(src ?? "")
      applyToSession(mode, src)
      // The write already saved; a failed refresh must not leave the crop
      // dialog open so Apply uploads the same image again.
      void refreshAfterWrite("profile", refreshProfile)
    } catch (cause) {
      const fallback = blob
        ? t("Upload failed")
        : mode === "avatar"
          ? t("Couldn't remove avatar")
          : t("Couldn't remove banner")
      setError(errorMessage(cause, fallback))
      throw cause
    } finally {
      setUploading(false)
    }
  }

  const inputs = () => (
    <>
      {fileInput()}
      <ImageCropDialog
        file={cropFile()}
        mode={cropMode()}
        applying={uploading()}
        onCancel={() => setCropFile(null)}
        onApply={async (blob) => {
          // Rejects on failure, so the crop dialog stays open with the error.
          await change(cropMode(), blob)
          setCropFile(null)
        }}
      />
    </>
  )

  return {
    inputs,
    error,
    hasBanner: () => !!userImageSrc(banner()),
    remove: (mode: MediaKind) => void change(mode).catch(() => {}),
    openFilePicker,
    profileBanner: banner,
    profileImage: image,
    refreshProfile,
    uploading,
  }
}
