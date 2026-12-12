import { createSignal, onSettled } from "solid-js"

import type { ClipPrivacy, GameRef, UserSummary } from "@/api/schema.gen"
import {
  exportScreenshot,
  type ScreenshotEdit,
} from "@/components/media/screenshot-edit"
import { loadLibraryEditorPage } from "@/components/routes/library/load-library-editor-page"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import { nullableClipDescription, parseTagString } from "@/lib/clip-fields"
import { copyTextToClipboard } from "@/lib/clipboard"
import { errorMessage } from "@/lib/error-message"
import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"

import { throwIfAborted } from "./clip-upload"
import {
  prepareSelectedClipFile,
  type PublishClipInput,
  type PublishPayload,
  type SelectedFile,
} from "./new-clip-helpers"
import { fetchUploadLimits } from "./new-clip-media"
import type { PublishClipFn } from "./upload-flow-context"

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
  select: (
    file: File | null,
    localDraft?: SelectedFile["localDraft"],
  ) => Promise<void>
  discard: () => void
  publish: (metadata: WebUploadMetadata) => Promise<void>
  retryLinkCopy: () => Promise<void>
}

export interface WebUploadMetadata {
  screenshotEdit?: ScreenshotEdit
  title: string
  description: string
  tags: string
  game: GameRef | null
  privacy: ClipPrivacy
  mentions: UserSummary[]
  /** Kept source range, in the picked file's timeline. */
  trim: { startMs: number; endMs: number }
  /** False when the range still covers the whole clip; skips the local cut. */
  trimmed: boolean
}

interface WebUploadState {
  picking: boolean
  selection: { file: SelectedFile; previewUrl: string | null } | null
  publishing: boolean
  /**
   * The pick's or the publish's failure. A pick only starts with nothing
   * selected and a publish only with a selection, so one slot covers both.
   */
  error: string | null
  /** An unlisted clip's link, kept after the copy failed so it can retry. */
  linkToCopy: string | null
}

type PublishOutcome = { error?: string; linkToCopy?: string }

type WebUploadEvent =
  | { type: "pick" }
  | { type: "picked"; file: SelectedFile; previewUrl: string | null }
  | { type: "pickFailed"; error: string }
  | { type: "publish" }
  | ({ type: "published" } & PublishOutcome)
  | { type: "clear" }

const initialWebUploadState: WebUploadState = {
  picking: false,
  selection: null,
  publishing: false,
  error: null,
  linkToCopy: null,
}

function webUploadReducer(
  state: WebUploadState,
  event: WebUploadEvent,
): WebUploadState {
  switch (event.type) {
    case "pick":
      return { ...state, picking: true, error: null }
    case "picked":
      return {
        ...state,
        picking: false,
        selection: { file: event.file, previewUrl: event.previewUrl },
      }
    case "pickFailed":
      return { ...state, picking: false, error: event.error }
    case "publish":
      return { ...state, publishing: true, error: null }
    case "published":
      return {
        ...state,
        publishing: false,
        error: event.error ?? state.error,
        linkToCopy: event.linkToCopy ?? state.linkToCopy,
      }
    case "clear":
      return { ...state, selection: null, error: null, linkToCopy: null }
  }
}

export function useWebUploadAction(
  publishClip: PublishClipFn,
): WebUploadAction {
  // The reducer's state in a plain variable, so guards see the last
  // dispatch at once; the signal mirrors it for rendering.
  let state = initialWebUploadState
  const [current, setCurrent] = createSignal(state, { ownedWrite: true })
  const dispatch = (event: WebUploadEvent) => {
    state = webUploadReducer(state, event)
    setCurrent(state)
  }

  // Owns the live object URL. Written only where the URL is created or
  // revoked.
  let previewUrl: string | null = null
  let disposed = false
  const revokePreviewUrl = () => {
    revokeObjectUrl(previewUrl, "upload preview URL")
    previewUrl = null
  }
  onSettled(() => () => {
    disposed = true
    revokePreviewUrl()
  })

  const clear = () => {
    revokePreviewUrl()
    dispatch({ type: "clear" })
  }

  const select = async (
    file: File | null,
    localDraft?: SelectedFile["localDraft"],
  ) => {
    if (!file || state.picking || state.publishing || state.selection) return
    dispatch({ type: "pick" })
    // Fetch the editor while the picked file is still being probed.
    const editorReady = loadLibraryEditorPage().catch(() => {})
    try {
      const prepared = await prepareSelectedClipFile(file)
      if (localDraft) prepared.localDraft = localDraft
      // Keep the current page, and the trigger's spinner, up until the
      // editor's chunk is here instead of blanking the main area.
      await editorReady
      // Unmounted while preparing: nothing would ever revoke a new URL.
      if (disposed) return
      revokePreviewUrl()
      const url = createObjectUrl(prepared.file, "upload preview URL")
      previewUrl = url
      dispatch({ type: "picked", file: prepared, previewUrl: url })
    } catch (cause) {
      dispatch({
        type: "pickFailed",
        error: errorMessage(cause, t("Could not prepare clip.")),
      })
    }
  }

  const discard = () => {
    if (state.publishing) return
    clear()
  }

  const publish = async (metadata: WebUploadMetadata) => {
    const selected = state.selection?.file
    if (!selected || state.publishing || state.linkToCopy) return
    dispatch({ type: "publish" })
    let outcome: PublishOutcome = {}
    try {
      const result = await publishClip(
        createDeferredWebUpload(selected, metadata),
      )
      if (!result.clipId) return
      if (metadata.privacy === "unlisted") {
        const link = absoluteClipHref(
          metadata.game?.slug ?? null,
          result.clipId,
          window.location.origin,
        )
        if (!(await copyUploadedClipLink(link))) {
          outcome = {
            linkToCopy: link,
            error: t("Upload started, but the clip link couldn't be copied."),
          }
          return
        }
      }
      clear()
    } catch (cause) {
      outcome = { error: errorMessage(cause, t("Could not start upload.")) }
    } finally {
      dispatch({ type: "published", ...outcome })
    }
  }

  const retryLinkCopy = async () => {
    const link = state.linkToCopy
    if (!link || state.publishing) return
    dispatch({ type: "publish" })
    let outcome: PublishOutcome = {}
    try {
      if (!(await copyUploadedClipLink(link))) {
        outcome = {
          error: t("Upload started, but the clip link couldn't be copied."),
        }
        return
      }
      clear()
    } finally {
      dispatch({ type: "published", ...outcome })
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
      return current().selection?.file ?? null
    },
    get previewUrl() {
      return current().selection?.previewUrl ?? null
    },
    select,
    discard,
    publish,
    retryLinkCopy,
  }
}

function createDeferredWebUpload(
  selected: SelectedFile,
  metadata: WebUploadMetadata,
): PublishClipInput {
  // Poster capture is slow, so the queue prepares it after the editor closes.
  // The original file uploads untouched; the server applies the trim at ingest.
  return {
    kind: "deferred",
    title: metadata.title,
    sizeBytes: selected.sizeBytes,
    thumbUrl: null,
    thumbBlurHash: null,
    prepare: (signal) => prepareWebUploadPayload(selected, metadata, signal),
  }
}

async function copyUploadedClipLink(link: string) {
  return copyTextToClipboard(link, { action: "copy uploaded clip link" })
}

async function prepareWebUploadPayload(
  selected: SelectedFile,
  metadata: WebUploadMetadata,
  signal: AbortSignal,
): Promise<PublishPayload> {
  throwIfAborted(signal, "Upload aborted")
  if (selected.contentType.startsWith("image/")) {
    if (metadata.screenshotEdit) {
      const uploadLimits = await fetchUploadLimits()
      selected = await prepareSelectedClipFile(
        await exportScreenshot(
          selected.file,
          metadata.screenshotEdit,
          uploadLimits,
        ),
      )
    }
  }
  return {
    file: selected.file,
    contentType: selected.contentType,
    title: metadata.title,
    description: nullableClipDescription(metadata.description),
    gameId: metadata.game?.id ?? null,
    privacy: metadata.privacy,
    width: selected.width,
    height: selected.height,
    durationMs: selected.durationMs,
    sizeBytes: selected.sizeBytes,
    mentionedUserIds: metadata.mentions.map((mention) => mention.id),
    tags: parseTagString(metadata.tags),
    trimStartMs: metadata.trimmed ? metadata.trim.startMs : undefined,
    trimEndMs: metadata.trimmed ? metadata.trim.endMs : undefined,
  }
}
