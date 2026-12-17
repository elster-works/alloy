import { createSignal, onSettled } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import type { ScreenshotEdit } from "@/components/media/screenshot-edit"
import { loadLibraryEditorPage } from "@/components/routes/library/load-library-editor-page"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import type { ClipMetadata } from "@/lib/clip-fields"
import { copyTextToClipboard } from "@/lib/clipboard"
import { normalizeTags } from "@/lib/contracts"
import { errorMessage } from "@/lib/error-message"
import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"

import type { PublishPayload, SelectedFile } from "./new-clip-helpers"

// The upload button is on every page, but picking a file is rare: the code
// that probes, edits and publishes a file loads on the first pick.
const loadHelpers = () => import("./new-clip-helpers")

// Kept once loaded: copying an unlisted clip's link needs the click that
// published it, and a wait for this code would use that click up.
let queue: typeof import("./upload-queue-store") | undefined
const loadQueue = async () => (queue ??= await import("./upload-queue-store"))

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
  readonly awaitingLinkCopy: boolean
  readonly selected: SelectedFile | null
  /** Object URL for the picked file, driving the editor's preview + trimmer. */
  readonly previewUrl: string | null
  select: (file: File | null) => Promise<void>
  discard: () => void
  publish: (metadata: WebUploadMetadata) => Promise<void>
  retryLinkCopy: () => Promise<void>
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
  /** Keep an unlisted link after a failed copy so retry never uploads twice. */
  linkToCopy: string | null
}

const initialState: WebUploadState = {
  picking: false,
  selected: null,
  previewUrl: null,
  publishing: false,
  error: null,
  linkToCopy: null,
}

export function useWebUploadAction(): WebUploadAction {
  // Guards need to see a pick or a publish before the next render.
  let state = initialState
  const [current, setCurrent] = createSignal(state, { ownedWrite: true })
  const update = (change: Partial<WebUploadState>) => {
    state = { ...state, ...change }
    setCurrent(state)
  }

  let disposed = false
  onSettled(() => () => {
    disposed = true
    revokeObjectUrl(state.previewUrl, "upload preview URL")
  })

  const clear = () => {
    revokeObjectUrl(state.previewUrl, "upload preview URL")
    update({ selected: null, previewUrl: null, error: null, linkToCopy: null })
  }

  const select = async (file: File | null) => {
    if (!file || state.picking || state.publishing || state.selected) return
    update({ picking: true, error: null })
    // Fetch the editor while the picked file is still being probed.
    const editorReady = loadLibraryEditorPage().catch(() => {})
    // Fetch the publish code too, so publishing doesn't wait on a download.
    const queueReady = loadQueue().catch(() => {})
    try {
      const { prepareSelectedClipFile } = await loadHelpers()
      const prepared = await prepareSelectedClipFile(file)
      // Keep the current page, and the trigger's spinner, up until the
      // editor's chunk is here instead of blanking the main area.
      await editorReady
      await queueReady
      // Unmounted while preparing: nothing would ever revoke a new URL.
      if (disposed) return
      update({
        picking: false,
        selected: prepared,
        previewUrl: createObjectUrl(prepared.file, "upload preview URL"),
      })
    } catch (cause) {
      update({
        picking: false,
        error: errorMessage(cause, t("Could not prepare clip.")),
      })
    }
  }

  const publish = async (metadata: WebUploadMetadata | null) => {
    const { selected, linkToCopy } = state
    if (!selected || state.publishing) return
    if (metadata ? linkToCopy : !linkToCopy) return
    update({ publishing: true, error: null })
    try {
      let link = linkToCopy
      if (metadata) {
        // Only a failed earlier fetch leaves this to load here.
        const { publishClip } = queue ?? (await loadQueue())
        const clipId = publishClip({
          title: metadata.title,
          sizeBytes: selected.sizeBytes,
          prepare: (signal) =>
            prepareWebUploadPayload(selected, metadata, signal),
        })
        if (metadata.privacy === "unlisted") {
          link = absoluteClipHref(
            metadata.game?.slug ?? null,
            clipId,
            window.location.origin,
          )
        }
      }
      if (
        link &&
        !(await copyTextToClipboard(link, {
          action: "copy uploaded clip link",
        }))
      ) {
        update({
          linkToCopy: link,
          error: t("Upload started, but the clip link couldn't be copied."),
        })
        return
      }
      clear()
    } catch (cause) {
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
    get awaitingLinkCopy() {
      return current().linkToCopy !== null
    },
    get selected() {
      return current().selected
    },
    get previewUrl() {
      return current().previewUrl
    },
    select,
    discard: () => {
      if (!state.publishing) clear()
    },
    publish,
    retryLinkCopy: () => publish(null),
  }
}

async function prepareWebUploadPayload(
  selected: SelectedFile,
  metadata: WebUploadMetadata,
  signal: AbortSignal,
): Promise<PublishPayload> {
  if (selected.contentType.startsWith("image/") && metadata.screenshotEdit) {
    const [
      { fetchUploadLimits },
      { exportScreenshot },
      { prepareSelectedClipFile },
    ] = await Promise.all([
      import("./new-clip-media"),
      import("@/components/media/screenshot-edit"),
      loadHelpers(),
    ])
    const limits = await fetchUploadLimits()
    signal.throwIfAborted()
    const edited = await exportScreenshot(
      selected.file,
      metadata.screenshotEdit,
      limits,
    )
    signal.throwIfAborted()
    selected = await prepareSelectedClipFile(edited)
  }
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
