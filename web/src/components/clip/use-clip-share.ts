import type { Accessor } from "solid-js"

import type { Clip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import { shareUrlWithFallback } from "@/lib/browser-share"
import { useActionFeedback } from "@/lib/use-action-feedback"

/** Shares the clip's public link, or copies it where sharing is unavailable. */
export function useClipShare(clip: Accessor<Clip>) {
  const { feedback, run } = useActionFeedback()

  const share = async () => {
    const { id, gameRef, title, privacy } = clip()
    await run(async () => {
      if (privacy === "private") throw new Error(t("Clip link is disabled"))
      const url = absoluteClipHref(
        gameRef?.slug ?? null,
        id,
        window.location.origin,
      )
      const result = await shareUrlWithFallback(url, {
        title,
        action: "share clip link",
      })
      if (result === "failed") throw new Error(t("Couldn't share clip"))
      return result !== "cancelled"
    }, t("Couldn't share clip"))
  }

  return { feedback, share }
}
