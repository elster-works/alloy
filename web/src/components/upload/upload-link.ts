import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import {
  copyPendingTextToClipboard,
  copyTextToClipboard,
} from "@/lib/clipboard"
import { randomId } from "@/lib/random-id"
import { toast } from "@/ui/lib/toast"

const COPY_OPTIONS = { action: "copy uploaded clip link" }

/** Follows one upload and hands out its link once the server has the clip. */
export interface UploadLink {
  /** The server accepted `clipId`. A later call with another id replaces it. */
  reserved: (clipId: string) => void
  /** The upload failed before the server accepted an id. */
  failed: () => void
  /** The upload was cancelled, so its link leads nowhere. */
  cancelled: () => void
}

/**
 * Shares the link of an upload that is about to start. Call it from the click
 * that starts the upload: that click is the browser's permission to write the
 * clipboard, even though the link only exists once the server reserved the
 * clip. Where the browser refuses, a toast offers the link instead.
 */
export function shareUploadLink(gameSlug: string | null): UploadLink {
  const toastId = `upload-link-${randomId()}`
  let resolve: (link: string) => void = () => {}
  let reject: (cause: Error) => void = () => {}
  const first = new Promise<string>((onResolve, onReject) => {
    resolve = onResolve
    reject = onReject
  })
  const copied = copyPendingTextToClipboard(first, COPY_OPTIONS)
  let shared: string | null = null

  return {
    reserved(clipId) {
      const link = absoluteClipHref(gameSlug, clipId, window.location.origin)
      const previous = shared
      if (previous === link) return
      shared = link
      if (previous !== null) {
        toast.warning(t("The clip link changed"), {
          ...copyOffer(toastId, link),
          description: t(
            "The upload had to start over. A link you copied before no longer works.",
          ),
        })
        return
      }
      resolve(link)
      void copied.then((ok) => {
        // Cancelled or replaced while the clipboard was busy.
        if (shared !== link) return
        if (ok) toast.success(t("Link copied"), { id: toastId })
        else {
          toast.info(t("Your clip link is ready"), {
            ...copyOffer(toastId, link),
            description: link,
          })
        }
      })
    },
    failed() {
      reject(new Error("The upload stopped before its link existed"))
    },
    cancelled() {
      shared = null
      reject(new Error("The upload was cancelled"))
      toast.dismiss(toastId)
    },
  }
}

/** A toast that stays until its Copy link button, a new gesture, is used. */
function copyOffer(id: string, link: string) {
  return {
    id,
    duration: Infinity,
    action: {
      label: t("Copy link"),
      onClick: () => void copyOfferedLink(link),
    },
  }
}

async function copyOfferedLink(link: string): Promise<void> {
  if (await copyTextToClipboard(link, COPY_OPTIONS)) {
    toast.success(t("Link copied"))
    return
  }
  // Without clipboard access, the text itself is all that can be offered.
  toast.error(t("Couldn't copy link"), {
    description: link,
    duration: Infinity,
  })
}
