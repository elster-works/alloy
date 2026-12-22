import { createSignal, onSettled } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import { isUploadableImage } from "@/components/media/image-signature"
import {
  exportScreenshot,
  isNeutralScreenshotEdit,
  type ScreenshotEdit,
} from "@/components/media/screenshot-edit"
import { loadLibraryEditorPage } from "@/components/routes/library/load-library-editor-page"
import { t } from "@/i18n"
import { clientLogger } from "@/lib/client-log"
import type { ClipMetadata } from "@/lib/clip-fields"
import { normalizeTags } from "@/lib/contracts"
import { holdDeploymentReload } from "@/lib/deployment-recovery"
import { errorMessage } from "@/lib/error-message"
import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"
import { useBeforeUnload } from "@/ui/hooks/use-event-listener"
import { toast } from "@/ui/lib/toast"

import {
  prepareSelectedClipFile,
  type PublishPayload,
  type SelectedFile,
} from "./new-clip-helpers"
import { fetchUploadLimits } from "./new-clip-media"
import { shareUploadLink } from "./upload-link"
import { publishClip } from "./upload-queue-store"

/**
 * The pick-and-publish flow behind every Upload button. Every field is a
 * reactive getter: read `action.selected` where it is used, don't
 * destructure it.
 */
export interface WebUploadAction {
  readonly available: boolean
  readonly picking: boolean
  readonly publishing: boolean
  readonly error: string | null
  readonly selected: SelectedFile | null
  /** A picked file that waits because the editor's code didn't load. */
  readonly blocked: SelectedFile | null
  /** Object URL for the picked file, driving the editor's preview + trimmer. */
  readonly previewUrl: string | null
  select: (file: File | null) => Promise<void>
  /** Loads the editor again for the blocked file. */
  retryEditor: () => Promise<void>
  discard: () => void
  publish: (metadata: WebUploadMetadata) => Promise<void>
}

export interface WebUploadMetadata extends ClipMetadata {
  screenshotEdit?: ScreenshotEdit
  privacy: ClipPrivacy
  /** Kept source range, in the picked file's timeline. */
  trim: { startMs: number; endMs: number }
  /** False when the range still covers the whole clip; skips the local cut. */
  trimmed: boolean
}

interface WebUploadState {
  picking: boolean
  selected: SelectedFile | null
  blocked: SelectedFile | null
  previewUrl: string | null
  publishing: boolean
  error: string | null
}

const initialState: WebUploadState = {
  picking: false,
  selected: null,
  blocked: null,
  previewUrl: null,
  publishing: false,
  error: null,
}

export function useWebUploadAction(): WebUploadAction {
  // Guards need to see a pick or a publish before the next render.
  let state = initialState
  const [current, setCurrent] = createSignal(state, { ownedWrite: true })
  const update = (change: Partial<WebUploadState>) => {
    state = { ...state, ...change }
    setCurrent(state)
  }

  // An edited screenshot is exported before its upload starts. From then on
  // the upload queue guards it.
  useBeforeUnload(() => current().publishing)

  let disposed = false
  let releaseReload = () => {}
  onSettled(() => () => {
    disposed = true
    releaseReload()
    revokeObjectUrl(state.previewUrl, "upload preview URL")
  })

  const clear = () => {
    releaseReload()
    revokeObjectUrl(state.previewUrl, "upload preview URL")
    update({ selected: null, blocked: null, previewUrl: null, error: null })
  }

  // Keep the current page, and the trigger's spinner, up until the editor's
  // code is here instead of blanking the main area. When it doesn't come, the
  // file waits for another try.
  const openEditor = async (
    file: SelectedFile,
    editor: Promise<unknown> = loadLibraryEditorPage(),
  ) => {
    try {
      await editor
    } catch (cause) {
      clientLogger.warn("[upload] Failed to load the upload editor.", cause)
      if (!disposed) update({ picking: false, blocked: file })
      return
    }
    // Unmounted while loading: nothing would ever revoke a new URL.
    if (disposed) return
    const previewUrl = createObjectUrl(file.file, "upload preview URL")
    if (!previewUrl) throw new Error(t("Could not prepare clip."))
    update({ picking: false, blocked: null, selected: file, previewUrl })
  }

  const pickFailed = (cause: unknown) => {
    releaseReload()
    if (disposed) return
    const error = errorMessage(cause, t("Could not prepare clip."))
    update({ picking: false, blocked: null, error })
    // A phone's upload button has no room for the reason.
    toast.error(error)
  }

  const busy = () =>
    state.picking || state.publishing || state.selected || state.blocked

  const select = async (file: File | null) => {
    if (!file || busy()) return
    update({ picking: true, error: null })
    releaseReload = holdDeploymentReload()
    // Fetch the editor while the picked file is still being probed.
    const editor = loadLibraryEditorPage()
    editor.catch(() => {})
    try {
      await openEditor(await prepareSelectedClipFile(file), editor)
    } catch (cause) {
      pickFailed(cause)
    }
  }

  const retryEditor = async () => {
    if (!state.blocked || state.picking) return
    update({ picking: true })
    try {
      await openEditor(state.blocked)
    } catch (cause) {
      pickFailed(cause)
    }
  }

  const publish = async (metadata: WebUploadMetadata) => {
    const { selected } = state
    if (!selected || state.publishing) return
    update({ publishing: true, error: null })
    // Claimed before anything is awaited: only the click itself may write to
    // the clipboard.
    const link =
      metadata.privacy === "unlisted"
        ? shareUploadLink(metadata.game?.slug ?? null)
        : undefined
    try {
      // An edit that can't be exported fails here, while the editor is still
      // open to change it.
      const file = await editedUploadFile(selected, metadata.screenshotEdit)
      if (disposed) {
        link?.cancelled()
        return
      }
      const payload = webUploadPayload(file, metadata)
      publishClip({
        title: payload.title,
        sizeBytes: payload.sizeBytes,
        prepare: () => Promise.resolve(payload),
        link,
      })
      clear()
    } catch (cause) {
      link?.failed()
      update({ error: errorMessage(cause, t("Could not start upload.")) })
    } finally {
      update({ publishing: false })
    }
  }

  return {
    available: Boolean(globalThis.File),
    get picking() {
      return current().picking
    },
    get publishing() {
      return current().publishing
    },
    get error() {
      return current().error
    },
    get selected() {
      return current().selected
    },
    get blocked() {
      return current().blocked
    },
    get previewUrl() {
      return current().previewUrl
    },
    select,
    retryEditor,
    discard: () => {
      if (!state.publishing && !state.picking) clear()
    },
    publish,
  }
}

/**
 * The file to upload: the picked one, or a PNG of it when it was edited or
 * the server wouldn't take it. Rejects when that PNG, which the server also
 * makes of other images, is over the instance's limits.
 */
async function editedUploadFile(
  selected: SelectedFile,
  edit: ScreenshotEdit | undefined,
): Promise<SelectedFile> {
  if (!edit) return selected
  const limits = await fetchUploadLimits()
  const unedited =
    isNeutralScreenshotEdit(edit) &&
    (await isUploadableImage(selected.file, selected.contentType))
  // A PNG holds at most four bytes per pixel and little else, so most images
  // need no trial export.
  const mayOutgrow =
    selected.contentType !== "image/png" &&
    selected.width * selected.height * 4 > limits.screenshotMaxBytes
  if (unedited && !mayOutgrow) return selected
  const exported = await exportScreenshot(selected.file, edit, limits)
  return unedited ? selected : prepareSelectedClipFile(exported)
}

function webUploadPayload(
  selected: SelectedFile,
  metadata: WebUploadMetadata,
): PublishPayload {
  return {
    file: selected.file,
    contentType: selected.contentType,
    title: metadata.title,
    description: metadata.description || null,
    gameId: metadata.game?.id ?? null,
    privacy: metadata.privacy,
    width: selected.width,
    height: selected.height,
    durationMs: selected.durationMs,
    sizeBytes: selected.sizeBytes,
    mentionedUserIds: metadata.mentions.map((mention) => mention.id),
    tags: normalizeTags(metadata.tags),
    trimStartMs: metadata.trimmed ? metadata.trim.startMs : undefined,
    trimEndMs: metadata.trimmed ? metadata.trim.endMs : undefined,
  }
}
