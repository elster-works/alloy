import { createSignal, onSettled, Show } from "solid-js"

import { useWebUploadActionContext } from "@/components/upload/upload-flow-context"
import { VideoPlayer } from "@/components/video/video-player"
import { t } from "@/i18n"
import { CLIP_TITLE_MAX, parseTagString } from "@/lib/clip-fields"
import { formatCalendarDate } from "@/lib/date-format"
import type { DesktopLibrary, LocalCapture } from "@/lib/desktop/library"
import { captureFile, captureRange, localMediaUrl } from "@/lib/desktop/media"
import { errorMessage } from "@/lib/error-message"
import { formatBytes } from "@/lib/storage-format"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
} from "@/ui/components/dialog"
import { Input } from "@/ui/components/input"
import { PencilIcon, Trash2Icon, UploadIcon, XIcon } from "@/ui/icons"

export function CaptureDialog(props: {
  recording: DesktopLibrary
  capture: LocalCapture
  onClose: () => void
  onChanged: () => Promise<void>
}) {
  const { recording } = props
  const upload = useWebUploadActionContext()
  const [busy, setBusy] = createSignal(false)
  const [preparing, setPreparing] = createSignal(false)
  const [editing, setEditing] = createSignal(false)
  const [name, setName] = createSignal("")
  const [confirm, setConfirm] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)
  const [unplayable, setUnplayable] = createSignal(false)
  const controller = new AbortController()
  onSettled(() => () => controller.abort())
  const url = () =>
    localMediaUrl(props.capture.mediaUrl, props.capture.id, "media")
  const still = () => props.capture.kind === "screenshot"
  const playbackRange = () => {
    const capture = props.capture
    if (capture.trimStartMs == null && capture.trimEndMs == null)
      return undefined
    const range = captureRange(capture)
    return range
      ? { start: range.startMs / 1000, end: range.endMs / 1000 }
      : undefined
  }
  const canExport = () =>
    still() ||
    (typeof recording.exportLibraryCapture === "function" &&
      typeof recording.releaseLibraryExport === "function")

  async function run(action: () => Promise<void>) {
    if (busy()) return
    setBusy(true)
    setError(null)
    try {
      await action()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  async function rename() {
    await recording.updateLibraryCapture({
      id: props.capture.id,
      title: name().trim(),
    })
    setEditing(false)
    await props.onChanged()
  }

  async function remove() {
    await recording.deleteLibraryCapture(props.capture.id)
    props.onClose()
    await props.onChanged()
  }

  async function prepareUpload() {
    const capture = props.capture
    setPreparing(true)
    const file = await captureFile(
      recording,
      capture,
      controller.signal,
    ).finally(() => setPreparing(false))
    if (controller.signal.aborted) return
    await upload.select(file, {
      title: capture.title,
      description: capture.description ?? "",
      tags: parseTagString(capture.tags ?? ""),
    })
    if (upload.error) setError(upload.error)
    else props.onClose()
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && (!busy() || preparing())) {
          controller.abort()
          props.onClose()
        }
      }}
    >
      <DialogContent class="max-h-[calc(100dvh-3rem)] w-[calc(100vw-3rem)] max-w-4xl overflow-y-auto rounded-xl">
        <div class="flex items-center gap-2 px-5 py-3">
          <DialogTitle class={editing() ? "sr-only" : "min-w-0 truncate"}>
            {props.capture.title}
          </DialogTitle>
          <Show
            when={editing()}
            fallback={
              <Show when={typeof recording.updateLibraryCapture === "function"}>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t("Rename")}
                  disabled={busy()}
                  onClick={() => {
                    setName(props.capture.title)
                    setEditing(true)
                  }}
                >
                  <PencilIcon />
                </Button>
              </Show>
            }
          >
            <form
              class="flex min-w-0 flex-1 items-center gap-2"
              onSubmit={(event) => {
                event.preventDefault()
                void run(rename)
              }}
            >
              <Input
                value={name()}
                maxlength={CLIP_TITLE_MAX}
                aria-label={t("Title")}
                onInput={(event) => setName(event.currentTarget.value)}
              />
              <Button
                type="button"
                variant="ghost"
                disabled={busy()}
                onClick={() => setEditing(false)}
              >
                {t("Cancel")}
              </Button>
              <Button type="submit" disabled={!name().trim() || busy()}>
                {t("Save")}
              </Button>
            </form>
          </Show>
          <DialogClose
            aria-label={t("Close")}
            disabled={busy() && !preparing()}
            class="text-foreground-muted hover:bg-surface-raised ml-auto grid size-8 shrink-0 place-items-center rounded-lg"
          >
            <XIcon class="size-4" />
          </DialogClose>
        </div>
        <div class="flex h-[min(56dvh,32rem)] items-center justify-center bg-black">
          <Show
            when={!unplayable() && url()}
            fallback={
              <p class="text-sm text-white">{t("Preview unavailable")}</p>
            }
          >
            {(src) => (
              <Show
                when={still()}
                fallback={
                  <VideoPlayer
                    anonymousMedia
                    src={src()}
                    sourceIdentity={props.capture.id}
                    playbackRange={playbackRange()}
                    class="size-full"
                    maxDisplayHeight="100%"
                    aspectRatio={
                      props.capture.width && props.capture.height
                        ? props.capture.width / props.capture.height
                        : undefined
                    }
                  />
                }
              >
                <img
                  crossorigin="anonymous"
                  src={src()}
                  alt={props.capture.title}
                  draggable={false}
                  class="size-full object-contain"
                  onError={(event) => {
                    if (event.currentTarget.isConnected) setUnplayable(true)
                  }}
                />
              </Show>
            )}
          </Show>
        </div>
        <Show when={!confirm() && error()}>
          <Callout class="mx-5 mt-3" tone="destructive">
            {error()}
          </Callout>
        </Show>
        <div class="flex flex-wrap items-center gap-2 px-5 py-4">
          <p class="text-foreground-dim mr-auto text-sm">
            {[
              props.capture.gameName,
              formatCalendarDate(props.capture.createdAt),
              formatBytes(props.capture.sizeBytes),
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
          <Show when={typeof recording.deleteLibraryCapture === "function"}>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              class="hover:text-danger"
              aria-label={t("Move to trash")}
              disabled={busy() || editing()}
              onClick={() => {
                setError(null)
                setConfirm(true)
              }}
            >
              <Trash2Icon />
            </Button>
          </Show>
          <Show when={typeof recording.revealLibraryCapture === "function"}>
            <Button
              type="button"
              variant="secondary"
              disabled={busy()}
              onClick={() =>
                run(() => recording.revealLibraryCapture(props.capture.id))
              }
            >
              {t("Show in folder")}
            </Button>
          </Show>
          <Show when={canExport() && url()}>
            <Button
              type="button"
              disabled={busy() || editing() || upload.picking}
              onClick={() => run(prepareUpload)}
            >
              <UploadIcon />
              {preparing() || upload.picking
                ? t("Preparing…")
                : t("Edit for upload")}
            </Button>
          </Show>
        </div>
        <ConfirmActionDialog
          open={confirm()}
          onOpenChange={(open) => {
            setError(null)
            setConfirm(open)
          }}
          title={t("Move to trash?")}
          description={t(
            "This moves “{title}” to the trash on this computer. Uploaded clips are unaffected.",
            { title: props.capture.title },
          )}
          confirmLabel={t("Move to trash")}
          pendingLabel={t("Moving…")}
          pending={busy()}
          error={error()}
          onConfirm={() => void run(remove)}
        />
      </DialogContent>
    </Dialog>
  )
}
