import { Dynamic, type JSX } from "@solidjs/web"
import { createEffect, createMemo, createSignal, For, Show } from "solid-js"

import { t } from "@/i18n"
import { clientLogger } from "@/lib/client-log"
import { Button } from "@/ui/components/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { Slider } from "@/ui/components/slider"
import {
  CropIcon,
  FlipHorizontal2Icon,
  FlipVertical2Icon,
  Redo2Icon,
  RotateCcwIcon,
  RotateCwIcon,
  Undo2Icon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { useImageZoom } from "./image-zoom"
import { ImageZoomControls } from "./image-zoom-controls"
import {
  canMoveScreenshotCropAt,
  CROP_HANDLE_NAMES,
  type CropHandle,
  DEFAULT_SCREENSHOT_EDIT,
  drawScreenshot,
  fitScreenshotCrop,
  isFullScreenshotCrop,
  moveScreenshotCrop,
  resizeScreenshotCrop,
  screenshotDimensions,
  type ScreenshotEdit,
} from "./screenshot-edit"
import { useScreenshotHistory } from "./use-screenshot-history"

const ASPECT_RATIOS = [
  "free",
  "original",
  "1:1",
  "16:9",
  "4:3",
  "3:2",
  "21:9",
  "9:16",
  "3:4",
  "2:3",
] as const

type CropDrag = {
  pointerId: number
  x: number
  y: number
  crop: ScreenshotEdit["crop"]
  action: CropHandle | "move" | "create"
}

const CROP_HANDLES = {
  n: "inset-x-3 top-0 h-3 cursor-ns-resize",
  s: "inset-x-3 bottom-0 h-3 cursor-ns-resize",
  e: "inset-y-3 right-0 w-3 cursor-ew-resize",
  w: "inset-y-3 left-0 w-3 cursor-ew-resize",
  nw: "top-0 left-0 size-5 cursor-nwse-resize border-t-2 border-l-2",
  ne: "top-0 right-0 size-5 cursor-nesw-resize border-t-2 border-r-2",
  sw: "bottom-0 left-0 size-5 cursor-nesw-resize border-b-2 border-l-2",
  se: "bottom-0 right-0 size-5 cursor-nwse-resize border-b-2 border-r-2",
} satisfies Record<CropHandle, string>

type ElementPointerEvent = PointerEvent & { currentTarget: HTMLElement }

/** Pixel aspect ratio for a ratio option, or null for a free crop. */
function aspectRatioValue(
  option: string,
  image: ImageBitmap | null,
): number | null {
  if (option === "free") return null
  if (option === "original") return image ? image.width / image.height : null
  const [width, height] = option.split(":")
  return Number(width) / Number(height)
}

/** Pointer position as a fraction of the element's box, clamped to 0..1. */
function pointerFraction(event: ElementPointerEvent) {
  const rect = event.currentTarget.getBoundingClientRect()
  return {
    x: Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width)),
    y: Math.max(0, Math.min(1, (event.clientY - rect.top) / rect.height)),
  }
}

function ratioLabel(option: string) {
  return option === "free"
    ? t("Free")
    : option === "original"
      ? t("Original")
      : option === "1:1"
        ? t("Square")
        : option
}

type OpenedScreenshot = {
  file: File | undefined
  mediaUrl: string | undefined
  image: ImageBitmap | null
  error: string | null
}

export function ScreenshotEditor(props: {
  file?: File
  mediaUrl?: string
  /** The edit the editor starts from; read once. */
  value: ScreenshotEdit
  onChange: (edit: ScreenshotEdit) => void
  disabled?: boolean
}) {
  const [cropping, setCropping] = createSignal(false)
  const history = useScreenshotHistory(
    () => props.value,
    (edit) => props.onChange(edit),
  )
  const value = () => history.snapshot().edit
  const aspectRatio = () => history.snapshot().aspectRatio
  let drag: CropDrag | null = null
  const view = useImageZoom(() => {
    drag = null
    history.commit()
  })
  let canvas: HTMLCanvasElement | undefined
  // The decoded bitmap (or failure) for the source it came from; a source
  // switch reads as loading until the new one decodes.
  const [opened, setOpened] = createSignal<OpenedScreenshot | null>(null)
  const current = createMemo(() => {
    const entry = opened()
    return entry &&
      entry.file === props.file &&
      entry.mediaUrl === props.mediaUrl
      ? entry
      : null
  })
  const image = () => current()?.image ?? null
  const error = () => current()?.error ?? null

  createEffect(
    () => ({ file: props.file, mediaUrl: props.mediaUrl }),
    ({ file, mediaUrl }) => {
      const controller = new AbortController()
      let bitmap: ImageBitmap | null = null
      const source = mediaUrl
        ? fetch(mediaUrl, { signal: controller.signal }).then((response) => {
            if (!response.ok) throw new Error("Could not read screenshot")
            return response.blob()
          })
        : file
          ? Promise.resolve(file)
          : Promise.reject(new Error("Screenshot is missing"))
      void source
        .then((blob) => createImageBitmap(blob))
        .then((loaded) => {
          bitmap = loaded
          if (controller.signal.aborted) loaded.close()
          else setOpened({ file, mediaUrl, image: loaded, error: null })
        })
        .catch((cause: unknown) => {
          if (controller.signal.aborted) return
          clientLogger.warn("[screenshot-editor] Failed to open image.", cause)
          setOpened({
            file,
            mediaUrl,
            image: null,
            error: t("Couldn't open image"),
          })
        })
      return () => {
        controller.abort()
        if (!bitmap) return
        const closed = bitmap
        closed.close()
        // Drop the closed bitmap rather than keep drawing from it.
        setOpened((entry) => (entry?.image === closed ? null : entry))
      }
    },
  )

  createEffect(
    () => ({ image: image(), edit: value(), zoom: view.zoom() }),
    ({ image: bitmap, edit, zoom }) => {
      if (canvas && bitmap && bitmap.width > 0 && bitmap.height > 0)
        drawScreenshot(canvas, bitmap, edit, 1600 * zoom)
    },
  )

  const dimensions = createMemo(
    () => {
      const bitmap = image()
      return bitmap
        ? screenshotDimensions(bitmap.width, bitmap.height, value().rotation)
        : { width: 16, height: 9 }
    },
    { equals: (a, b) => a.width === b.width && a.height === b.height },
  )
  const ratio = () => aspectRatioValue(aspectRatio(), image())
  const transform = (
    change: Partial<ScreenshotEdit>,
    { preview = false, aspect = aspectRatio() } = {},
  ) => {
    const next = { ...value(), ...change }
    const bitmap = image()
    const size = bitmap
      ? screenshotDimensions(bitmap.width, bitmap.height, next.rotation)
      : dimensions()
    next.crop = fitScreenshotCrop(
      DEFAULT_SCREENSHOT_EDIT.crop,
      size,
      aspectRatioValue(aspect, bitmap),
    )
    history.change(next, aspect, preview)
  }
  const rotate = (by: number) =>
    transform({ rotation: ((value().rotation + by + 540) % 360) - 180 })

  const hasCrop = () => !isFullScreenshotCrop(value().crop)
  const edited = () =>
    value().rotation !== 0 || value().flipX || value().flipY || hasCrop()
  const unavailable = () => Boolean(props.disabled) || !image()
  const outputWidth = () =>
    Math.max(1, Math.round(dimensions().width * value().crop.width))
  const outputHeight = () =>
    Math.max(1, Math.round(dimensions().height * value().crop.height))

  const handleHistoryKeyDown = (event: KeyboardEvent) => {
    if (unavailable() || !(event.ctrlKey || event.metaKey) || event.altKey)
      return
    const target = event.target
    if (
      target instanceof HTMLElement &&
      target.closest(
        "textarea, [contenteditable=true], input:not([type=range])",
      )
    )
      return
    const key = event.key.toLowerCase()
    if (key !== "z" && key !== "y") return
    event.preventDefault()
    event.stopPropagation()
    if (key === "y" || event.shiftKey) history.redo()
    else history.undo()
  }

  const adjustCrop = (
    start: ScreenshotEdit["crop"],
    action: CropHandle | "move",
    dx: number,
    dy: number,
  ) => {
    const crop =
      action === "move"
        ? moveScreenshotCrop(start, dx, dy)
        : resizeScreenshotCrop(start, action, dx, dy, dimensions(), ratio())
    history.change({ ...value(), crop }, aspectRatio(), true)
  }

  // Shift + arrow resizes from the bottom-right corner like the matching handle.
  const handleCropKeyDown = (event: KeyboardEvent) => {
    if (!cropping() || unavailable()) return
    const dx =
      event.key === "ArrowLeft" ? -0.01 : event.key === "ArrowRight" ? 0.01 : 0
    const dy =
      event.key === "ArrowUp" ? -0.01 : event.key === "ArrowDown" ? 0.01 : 0
    if (!dx && !dy) return
    event.preventDefault()
    adjustCrop(value().crop, event.shiftKey ? "se" : "move", dx, dy)
  }

  const handleCropPointerDown = (event: ElementPointerEvent) => {
    if (unavailable() || !cropping() || event.button !== 0 || !event.isPrimary)
      return
    event.currentTarget.focus()
    const { x, y } = pointerFraction(event)
    const crop = value().crop
    const target = event.target
    const handle =
      target instanceof HTMLElement ? target.dataset.cropHandle : undefined
    const action =
      CROP_HANDLE_NAMES.find((name) => name === handle) ??
      (canMoveScreenshotCropAt(crop, x, y) ? "move" : "create")
    drag = { action, pointerId: event.pointerId, x, y, crop: { ...crop } }
    event.currentTarget.setPointerCapture(event.pointerId)
  }

  const handleCropPointerMove = (event: ElementPointerEvent) => {
    const start = drag
    if (
      !start ||
      start.pointerId !== event.pointerId ||
      props.disabled ||
      !cropping()
    )
      return
    const { x, y } = pointerFraction(event)
    const dx = x - start.x
    const dy = y - start.y
    if (start.action !== "create") {
      adjustCrop(start.crop, start.action, dx, dy)
      return
    }
    const width = Math.abs(dx)
    const height = Math.abs(dy)
    if (width < 0.01 || height < 0.01) return
    const crop = fitScreenshotCrop(
      { x: start.x, y: start.y, width, height },
      dimensions(),
      ratio(),
    )
    // Fitting centers the rectangle. Anchor it at the initial pointer instead.
    crop.x = dx < 0 ? start.x - crop.width : start.x
    crop.y = dy < 0 ? start.y - crop.height : start.y
    history.change({ ...value(), crop }, aspectRatio(), true)
  }

  const finishCropDrag = (event: ElementPointerEvent) => {
    if (drag?.pointerId !== event.pointerId) return
    drag = null
    if (
      event.type === "pointerup" &&
      event.currentTarget.hasPointerCapture(event.pointerId)
    )
      event.currentTarget.releasePointerCapture(event.pointerId)
    history.commit()
  }

  const tools = (): {
    label: string
    icon: (props: { class?: string }) => JSX.Element
    pressed?: boolean
    action: () => void
  }[] => [
    {
      label: t("Crop"),
      icon: CropIcon,
      pressed: cropping(),
      action: () => setCropping(!cropping()),
    },
    {
      label: t("Rotate left"),
      icon: RotateCcwIcon,
      action: () => rotate(-90),
    },
    {
      label: t("Rotate right"),
      icon: RotateCwIcon,
      action: () => rotate(90),
    },
    {
      label: t("Flip horizontal"),
      icon: FlipHorizontal2Icon,
      pressed: value().flipX,
      action: () => transform({ flipX: !value().flipX }),
    },
    {
      label: t("Flip vertical"),
      icon: FlipVertical2Icon,
      pressed: value().flipY,
      action: () => transform({ flipY: !value().flipY }),
    },
  ]

  return (
    <div
      class="flex min-h-0 min-w-0 flex-1 flex-col gap-3"
      onKeyDown={handleHistoryKeyDown}
    >
      <div
        ref={view.viewportRef}
        class={cn(
          "[container-type:size] relative grid h-[52dvh] min-h-0 place-items-center overflow-hidden rounded-md lg:h-auto lg:flex-1",
          view.zoom() > 1 &&
            !cropping() &&
            "cursor-grab active:cursor-grabbing",
        )}
        style={{ "touch-action": "none" }}
        onPointerDown={(event) => {
          if (!unavailable() && (!cropping() || event.button === 1))
            view.startPan(event)
        }}
        onPointerMove={(event) => view.movePan(event)}
        onPointerUp={(event) => view.endPan(event)}
        onPointerCancel={(event) => view.endPan(event)}
      >
        <Show when={error()}>
          {(message) => (
            <p role="alert" class="text-destructive px-4 text-sm">
              {message()}
            </p>
          )}
        </Show>
        <div
          ref={view.contentRef}
          class={cn(
            "relative overflow-hidden bg-black focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
            cropping() && "cursor-crosshair",
          )}
          style={{
            ...view.style(),
            "touch-action": cropping() ? "none" : "auto",
            width: `min(100cqw, calc(100cqh * ${dimensions().width / dimensions().height}))`,
            "aspect-ratio": String(dimensions().width / dimensions().height),
          }}
          tabindex={cropping() && !unavailable() ? 0 : undefined}
          role={cropping() ? "group" : undefined}
          aria-label={cropping() ? t("Crop") : undefined}
          aria-description={
            cropping()
              ? t("Arrow keys move the crop. Shift + arrow keys resize it.")
              : undefined
          }
          onKeyDown={handleCropKeyDown}
          onKeyUp={history.commit}
          onBlur={history.commit}
          onPointerDown={handleCropPointerDown}
          onPointerMove={handleCropPointerMove}
          onPointerUp={finishCropDrag}
          onPointerCancel={finishCropDrag}
        >
          <canvas
            ref={(element) => (canvas = element)}
            aria-label={t("Screenshot preview")}
            class="block h-auto w-full"
          />
          <Show when={image() && (cropping() || edited())}>
            <div
              aria-hidden="true"
              class={cn(
                "absolute shadow-[0_0_0_9999px_#000a]",
                cropping() &&
                  "outline outline-1 -outline-offset-1 outline-white/80",
                cropping() && hasCrop()
                  ? "pointer-events-auto cursor-move"
                  : "pointer-events-none",
              )}
              style={{
                left: `${value().crop.x * 100}%`,
                top: `${value().crop.y * 100}%`,
                width: `${value().crop.width * 100}%`,
                height: `${value().crop.height * 100}%`,
              }}
            >
              <Show when={cropping()}>
                <div class="absolute inset-x-0 top-1/3 h-1/3 border-y border-white/20" />
                <div class="absolute inset-y-0 left-1/3 w-1/3 border-x border-white/20" />
                <For each={CROP_HANDLE_NAMES}>
                  {(handle) => (
                    <div
                      data-crop-handle={handle}
                      class={cn(
                        "pointer-events-auto absolute z-10 border-white",
                        CROP_HANDLES[handle],
                      )}
                    />
                  )}
                </For>
                <Show when={hasCrop()}>
                  <span class="absolute bottom-2 left-1/2 max-w-[calc(100%-1rem)] -translate-x-1/2 truncate rounded-sm border border-white/10 bg-black px-2 py-1 font-mono text-[10px] leading-none text-white/90 tabular-nums shadow-sm">
                    {outputWidth()} × {outputHeight()}
                  </span>
                </Show>
              </Show>
            </div>
          </Show>
        </div>
      </div>
      <div
        role="group"
        aria-label={t("Image tools")}
        class="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2"
      >
        <div class="flex items-center gap-1">
          <For each={tools()} keyed={(tool) => tool.label}>
            {(tool) => (
              <Button
                type="button"
                variant={tool().pressed ? "secondary" : "ghost"}
                size="icon-sm"
                aria-label={tool().label}
                title={tool().label}
                aria-pressed={
                  tool().pressed === undefined
                    ? undefined
                    : tool().pressed
                      ? "true"
                      : "false"
                }
                disabled={unavailable()}
                onClick={() => tool().action()}
                class={cn(
                  "size-9",
                  tool().pressed && "text-accent bg-accent-soft",
                )}
              >
                <Dynamic component={tool().icon} />
              </Button>
            )}
          </For>
        </div>
        <div class="flex w-44 items-center gap-3">
          <Slider
            aria-label={t("Rotation")}
            min={-180}
            max={180}
            step={1}
            value={[value().rotation]}
            disabled={unavailable()}
            size="touch"
            onValueCommit={history.commit}
            onValueChange={(next: number | number[]) =>
              transform(
                { rotation: Array.isArray(next) ? (next[0] ?? 0) : next },
                { preview: true },
              )
            }
          />
          <output
            aria-label={t("Rotation")}
            class="text-foreground-muted w-12 shrink-0 text-right font-mono text-xs tabular-nums"
          >
            {value().rotation}°
          </output>
        </div>
        <ImageZoomControls
          zoom={view.zoom()}
          onChange={view.changeZoom}
          disabled={unavailable()}
        />
        <div class="ml-auto flex items-center gap-3">
          <Select
            value={aspectRatio()}
            disabled={unavailable()}
            onValueChange={(selected: string | null) => {
              const next = ASPECT_RATIOS.find((option) => option === selected)
              if (!next || !image()) return
              setCropping(true)
              transform({}, { aspect: next })
            }}
          >
            <SelectTrigger
              size="sm"
              aria-label={t("Aspect ratio")}
              class="border-transparent bg-transparent hover:border-transparent focus-visible:border-transparent disabled:bg-transparent"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent align="end">
              <For each={ASPECT_RATIOS}>
                {(option) => (
                  <SelectItem value={option}>{ratioLabel(option)}</SelectItem>
                )}
              </For>
            </SelectContent>
          </Select>
          {/* Sized to the uncropped readout, the widest the crop can produce:
              a narrower one could unwrap the toolbar mid-drag, which resizes
              the viewport and moves the image under the pointer. */}
          <span
            aria-label={t("Image dimensions")}
            class="text-foreground-faint grid font-mono text-xs tabular-nums"
          >
            <span aria-hidden="true" class="invisible col-start-1 row-start-1">
              {`${dimensions().width} × ${dimensions().height}`}
            </span>
            <span class="col-start-1 row-start-1 text-right">
              {image() ? `${outputWidth()} × ${outputHeight()}` : "—"}
            </span>
          </span>
          <div class="flex items-center gap-1">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              class="size-9"
              aria-label={t("Undo")}
              title={t("Undo (Ctrl+Z)")}
              disabled={unavailable() || !history.canUndo()}
              onClick={() => history.undo()}
            >
              <Undo2Icon />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              class="size-9"
              aria-label={t("Redo")}
              title={t("Redo (Ctrl+Shift+Z)")}
              disabled={unavailable() || !history.canRedo()}
              onClick={() => history.redo()}
            >
              <Redo2Icon />
            </Button>
          </div>
        </div>
      </div>
    </div>
  )
}
