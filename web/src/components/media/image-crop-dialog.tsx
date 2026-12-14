import {
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  Show,
} from "solid-js"

import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"
import { useDialogAction } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/ui/components/dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { Slider } from "@/ui/components/slider"
import { CircleAlertIcon, ImageIcon, MinusIcon, PlusIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  clampZoom,
  CROP_CONFIG,
  cropLayout,
  type CropMode,
  isCropCovered,
  loadImage,
  MAX_PREVIEW_ZOOM,
  type Point,
  readElementSize,
  renderCrop,
  type Size,
} from "./image-crop-utils"

/** A load result, for the object URL (one per open session) it came from. */
type CropSource =
  | { url: string; image: HTMLImageElement; error: null }
  | { url: string; image: null; error: string }

type StagePointerEvent = PointerEvent & { currentTarget: HTMLDivElement }

export function ImageCropDialog(props: {
  file: File | null
  mode: CropMode
  /** The caller's own work after `onApply`, e.g. an upload. */
  applying?: boolean
  onApply: (blob: Blob) => Promise<void>
  onCancel: () => void
}) {
  const config = () => CROP_CONFIG[props.mode]
  const [stage, setStage] = createSignal<HTMLDivElement | undefined>(
    undefined,
    {
      ownedWrite: true,
    },
  )
  // Pan bookkeeping changes on every pointer event and never renders.
  let drag: { pointerId: number; origin: Point; startOffset: Point } | null =
    null
  const [source, setSource] = createSignal<CropSource | null>(null)
  const [view, setView] = createSignal<{
    url: string
    zoom: number
    offset: Point
  } | null>(null)
  const [stageSize, setStageSize] = createSignal<Size>(
    { height: 0, width: 0 },
    { equals: (a, b) => a.height === b.height && a.width === b.width },
  )
  const apply = useDialogAction()

  // Each open session reads the file through its own object URL, revoked
  // when the dialog closes or the file changes. Loaded images and the view
  // belong to the URL they were made for, so reopening, even with the same
  // file, starts fresh without resetting anything.
  const sessionUrl = createMemo(() => {
    const file = props.file
    if (!file) return null
    const url = createObjectUrl(file, "crop source")
    onCleanup(() => revokeObjectUrl(url, "crop source"))
    return url ?? ""
  })
  const current = createMemo((): CropSource | null => {
    const url = sessionUrl()
    if (url === null) return null
    if (url === "") {
      return { url, image: null, error: t("Couldn't load image") }
    }
    const entry = source()
    return entry?.url === url ? entry : null
  })
  const layout = createMemo(() => {
    const source = current()
    const stage = stageSize()
    if (!source?.image || !stage.width || !stage.height) return null
    return { ...source, ...cropLayout(source.image, stage, props.mode) }
  })
  const preview = createMemo(() => {
    const crop = layout()
    if (!crop) return null
    const saved = view()
    const active = saved?.url === crop.url ? saved : null
    const zoom = clampZoom(active?.zoom ?? crop.minimumZoom, crop.minimumZoom)
    const offset = crop.constrain(zoom, active?.offset ?? { x: 0, y: 0 })
    return {
      zoom,
      offset,
      placement: crop.place(zoom, offset),
      frame: crop.frame,
      image: crop.image,
    }
  })

  createEffect(sessionUrl, (url) => {
    drag = null
    apply.clearError()
    if (!url) return
    let active = true
    loadImage(url).then(
      (image) => {
        if (active) setSource({ url, image, error: null })
      },
      (cause: unknown) => {
        if (!active) return
        setSource({
          url,
          image: null,
          error: errorMessage(cause, t("Couldn't load image")),
        })
      },
    )
    return () => {
      active = false
    }
  })

  // Stores the stage's layout size when it changed. clientWidth ignores the
  // dialog's open transform, which would skew a bounding-rect measure.
  const measureStage = () => {
    const nextSize = readElementSize(stage())
    if (nextSize) setStageSize(nextSize)
    return nextSize
  }

  // The stage mounts with the dialog's popup; the observer measures it once
  // it is laid out and follows later changes.
  createEffect(stage, (node) => {
    if (!node) return
    const observer = new ResizeObserver(measureStage)
    observer.observe(node)
    return () => observer.disconnect()
  })

  const busy = () => props.applying || apply.pending()
  const actionError = () => current()?.error ?? apply.error()

  function handlePointerDown(event: StagePointerEvent) {
    const shown = preview()
    if (!shown || props.applying) return
    measureStage()
    event.currentTarget.setPointerCapture(event.pointerId)
    drag = {
      origin: { x: event.clientX, y: event.clientY },
      pointerId: event.pointerId,
      startOffset: shown.offset,
    }
  }

  // Read the live size during gestures: a resize can precede its observer.
  function changeView(zoom: number, offset: Point, size: Size | null) {
    const crop = layout()
    if (!crop) return
    const live = size ? cropLayout(crop.image, size, props.mode) : crop
    setView({ url: crop.url, zoom, offset: live.constrain(zoom, offset) })
  }

  function handlePointerMove(event: StagePointerEvent) {
    const shown = preview()
    if (!drag || drag.pointerId !== event.pointerId || !shown) return
    changeView(
      shown.zoom,
      {
        x: drag.startOffset.x + event.clientX - drag.origin.x,
        y: drag.startOffset.y + event.clientY - drag.origin.y,
      },
      measureStage(),
    )
  }

  function finishDrag(event: StagePointerEvent) {
    if (drag?.pointerId !== event.pointerId) return
    drag = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }

  const minimumZoom = () => layout()?.minimumZoom ?? 1

  function handleZoomChange(value: number | number[]) {
    const shown = preview()
    if (!shown) return
    const zoom = Array.isArray(value) ? (value[0] ?? 1) : value
    changeView(
      clampZoom(zoom, minimumZoom()),
      shown.offset,
      readElementSize(stage()),
    )
  }

  const applyDisabled = () => {
    const shown = preview()
    return !shown || !isCropCovered(shown.frame, shown.placement) || busy()
  }

  function handleApplyClick() {
    const file = props.file
    const shown = preview()
    if (!file || !shown || applyDisabled()) return
    apply.submit(async () => {
      const size = readElementSize(stage()) ?? stageSize()
      const blob = await renderCrop(
        shown.image,
        size,
        props.mode,
        shown.zoom,
        shown.offset,
        file.type,
      )
      await props.onApply(blob)
    }, t("Couldn't crop image"))
  }

  const handleOpenChange = (next: boolean, details?: { cancel(): void }) => {
    if (next) return
    if (busy()) return details?.cancel()
    apply.clearError()
    props.onCancel()
  }

  return (
    <Dialog open={props.file !== null} onOpenChange={handleOpenChange}>
      {/* Rendered at the body: callers sit inside forms (the game editor),
          and a dialog rendered in place would join that form. */}
      <DialogContent
        container={document.body}
        variant="secondary"
        class="flex max-h-[calc(100vh-24px)] w-[min(640px,calc(100vw-24px))] max-w-none flex-col"
      >
        <DialogHeader>
          <DialogTitle>{config().label}</DialogTitle>
        </DialogHeader>

        <DialogBody class="flex min-h-0 flex-col gap-6 py-6">
          <div
            class={cn(
              "relative mx-auto w-full max-w-[560px] overflow-hidden rounded-md bg-surface-sunken",
              config().stageClass,
            )}
            ref={(node) => setStage(node)}
          >
            <Show
              when={preview()}
              fallback={
                <div class="bg-surface-sunken text-foreground-faint absolute inset-0 grid place-items-center">
                  <ImageIcon class="size-8" />
                </div>
              }
            >
              {(shown) => (
                <div
                  role="application"
                  aria-label={t("Drag image to reposition crop")}
                  class="absolute inset-0 cursor-grab touch-none overflow-hidden active:cursor-grabbing"
                  onPointerDown={handlePointerDown}
                  onPointerMove={handlePointerMove}
                  onPointerUp={finishDrag}
                  onPointerCancel={finishDrag}
                >
                  <img
                    alt=""
                    draggable={false}
                    src={shown().image.src}
                    class="pointer-events-none absolute max-w-none opacity-45 select-none"
                    style={{
                      height: `${shown().placement.height}px`,
                      left: `${shown().placement.left}px`,
                      top: `${shown().placement.top}px`,
                      width: `${shown().placement.width}px`,
                    }}
                  />
                  <div
                    class="ring-accent pointer-events-none absolute overflow-hidden ring-3 ring-inset"
                    style={{
                      height: `${shown().frame.height}px`,
                      left: `${shown().frame.x}px`,
                      top: `${shown().frame.y}px`,
                      width: `${shown().frame.width}px`,
                    }}
                  >
                    <img
                      alt=""
                      draggable={false}
                      src={shown().image.src}
                      class="pointer-events-none absolute max-w-none select-none"
                      style={{
                        height: `${shown().placement.height}px`,
                        left: `${shown().placement.left - shown().frame.x}px`,
                        top: `${shown().placement.top - shown().frame.y}px`,
                        width: `${shown().placement.width}px`,
                      }}
                    />
                  </div>
                </div>
              )}
            </Show>
          </div>

          <div class="flex items-center gap-3">
            <MinusIcon class="text-foreground-faint size-4 shrink-0" />
            <Slider
              aria-label={t("Zoom")}
              min={minimumZoom()}
              max={MAX_PREVIEW_ZOOM}
              step={0.01}
              value={preview()?.zoom ?? 1}
              onValueChange={handleZoomChange}
              disabled={!preview() || busy()}
            />
            <PlusIcon class="text-foreground-faint size-4 shrink-0" />
          </div>
          <Show when={actionError()}>
            {(message) => (
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <span>{message()}</span>
              </Callout>
            )}
          </Show>
        </DialogBody>

        <DialogFooter>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => handleOpenChange(false)}
            disabled={busy()}
          >
            {t("Cancel")}
          </Button>
          <FeedbackButton
            type="button"
            variant="primary"
            size="sm"
            onClick={handleApplyClick}
            disabled={applyDisabled()}
            state={busy() ? "pending" : actionError() ? "error" : "idle"}
            pendingLabel={t("Applying...")}
            errorLabel={t("Try again")}
          >
            {t("Apply")}
          </FeedbackButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
