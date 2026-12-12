import { createSignal, onSettled, Show } from "solid-js"

import { ToolbarChipButton } from "@/components/clip/toolbar-controls"
import { t } from "@/i18n"
import { CLIP_TITLE_MAX } from "@/lib/clip-fields"
import type { DesktopLibrary, StagedImport } from "@/lib/desktop/library"
import { errorMessage } from "@/lib/error-message"
import { formatBytes } from "@/lib/storage-format"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from "@/ui/components/dialog"
import { Input } from "@/ui/components/input"
import { PlusIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

export function ImportCapture(props: {
  recording: DesktopLibrary
  onImported: () => Promise<void>
}) {
  const { recording } = props
  if (
    typeof recording.importLibraryFile !== "function" ||
    typeof recording.commitStagedLibraryImport !== "function" ||
    typeof recording.discardStagedLibraryImport !== "function"
  )
    return null
  const [picked, setPicked] = createSignal<StagedImport | null>(null)
  const [busy, setBusy] = createSignal(false)
  const [title, setTitle] = createSignal("")
  const [game, setGame] = createSignal("")
  const [failure, setFailure] = createSignal<string | null>(null)
  let disposed = false
  let committing = false
  function discard(file: StagedImport) {
    void recording.discardStagedLibraryImport(file.id).catch(() => undefined)
  }
  onSettled(() => () => {
    disposed = true
    const file = picked()
    if (file && !committing) discard(file)
  })

  async function pick() {
    setBusy(true)
    setFailure(null)
    try {
      const file = await recording.importLibraryFile()
      if (!file) return
      if (disposed) return discard(file)
      setPicked(file)
      setTitle(file.title.slice(0, CLIP_TITLE_MAX))
      setGame("")
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  function cancel() {
    const file = picked()
    if (committing || !file) return
    discard(file)
    setPicked(null)
  }

  async function save() {
    const file = picked()
    if (!file || committing || !title().trim()) return
    committing = true
    setBusy(true)
    try {
      await recording.commitStagedLibraryImport({
        id: file.id,
        title: title().trim(),
        gameName: game().trim(),
        gameIconUrl: null,
      })
      setPicked(null)
      if (!disposed) await props.onImported()
    } catch (cause) {
      if (disposed) discard(file)
      else setFailure(errorMessage(cause))
    } finally {
      committing = false
      setBusy(false)
    }
  }

  return (
    <>
      <ToolbarChipButton
        icon={<PlusIcon />}
        label={t("Import")}
        disabled={busy()}
        onClick={pick}
      />
      <Dialog
        open={picked() !== null}
        onOpenChange={(open) => {
          if (!open) cancel()
        }}
      >
        <DialogContent>
          <form
            onSubmit={(event) => {
              event.preventDefault()
              void save()
            }}
          >
            <DialogHeader>
              <DialogTitle>{t("Import to local captures")}</DialogTitle>
              <p class="text-foreground-dim text-sm break-all">
                {picked()?.fileName} · {formatBytes(picked()?.sizeBytes ?? 0)}
              </p>
            </DialogHeader>
            <DialogBody class="space-y-4">
              <label class="flex flex-col gap-2 text-sm font-medium">
                {t("Title")}
                <Input
                  required
                  maxlength={CLIP_TITLE_MAX}
                  value={title()}
                  onInput={(event) => setTitle(event.currentTarget.value)}
                />
              </label>
              <label class="flex flex-col gap-2 text-sm font-medium">
                {t("Game (optional)")}
                <Input
                  maxlength={100}
                  value={game()}
                  onInput={(event) => setGame(event.currentTarget.value)}
                />
              </label>
              <Show when={failure()}>
                <Callout tone="destructive">{failure()}</Callout>
              </Show>
            </DialogBody>
            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                disabled={busy()}
                onClick={cancel}
              >
                {t("Cancel")}
              </Button>
              <Button type="submit" disabled={busy() || !title().trim()}>
                {t("Import")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}
