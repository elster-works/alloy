import { t } from "@/i18n"

export function sourceKey(source: string | File): string {
  return typeof source === "string"
    ? `url:${source}`
    : `file:${source.name}:${source.size}:${source.lastModified}`
}

export function mediaErrorMessage(video: HTMLVideoElement | null): string {
  const error = video?.error
  switch (error?.code) {
    case MediaError.MEDIA_ERR_ABORTED:
      return t("Video loading was aborted.")
    case MediaError.MEDIA_ERR_NETWORK:
      return t("Network error while loading the video.")
    case MediaError.MEDIA_ERR_DECODE:
      return t("The browser could not decode this video.")
    case MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED:
      return t("This video source is not supported by the browser.")
    default:
      return t("Video playback failed.")
  }
}
