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
  /** Object URL for the picked file, driving the editor's preview + trimmer. */
  readonly previewUrl: string | null
  select: (file: File | null) => Promise<void>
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
  previewUrl: string | null
  publishing: boolean
  error: string | null
}

const initialState: WebUploadState = {
  picking: false,
  selected: null,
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
    update({ selected: null, previewUrl: null, error: null })
  }

  const pickFailed = (cause: unknown) => {
    releaseReload()
    if (disposed) return
    const error = errorMessage(cause, t("Could not prepare clip."))
    update({ picking: false, error })
    // A phone's upload button has no room for the reason.
    toast.error(error)
  }

  const busy = () => state.picking || state.publishing || state.selected

  const select = async (file: File | null) => {
    if (!file || busy()) return
    update({ picking: true, error: null })
    releaseReload = holdDeploymentReload()
    try {
      const [prepared] = await Promise.all([
        prepareSelectedClipFile(file),
        loadLibraryEditorPage(),
      ])
      if (disposed) return
      const previewUrl = createObjectUrl(prepared.file, "upload preview URL")
      if (!previewUrl) throw new Error(t("Could not prepare clip."))
      update({ picking: false, selected: prepared, previewUrl })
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
      publishClip({ payload: webUploadPayload(file, metadata), link })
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
    get previewUrl() {
      return current().previewUrl
    },
    select,
    discard: () => {
      if (!state.publishing && !state.picking) clear()
    },
    publish,
  }
}

/**
 * The file to upload: the picked one, or a PNG of it when it was edited or
 * the server wouldn't accept its bytes as-is.
 */
async function editedUploadFile(
  selected: SelectedFile,
  edit: ScreenshotEdit | undefined,
): Promise<SelectedFile> {
  if (!edit) return selected
  const unedited =
    isNeutralScreenshotEdit(edit) &&
    (await isUploadableImage(selected.file, selected.contentType))
  if (unedited) return selected
  const limits = await fetchUploadLimits()
  return prepareSelectedClipFile(
    await exportScreenshot(selected.file, edit, limits),
  )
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
