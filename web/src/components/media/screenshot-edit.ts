import { api } from "@/api/client"
import type { UploadLimits } from "@/api/schema.gen"
import { t } from "@/i18n"
import { formatBytes } from "@/lib/storage-format"

export type ScreenshotEdit = {
  rotation: number
  flipX: boolean
  flipY: boolean
  crop: { x: number; y: number; width: number; height: number }
}
export const DEFAULT_SCREENSHOT_EDIT: ScreenshotEdit = {
  rotation: 0,
  flipX: false,
  flipY: false,
  crop: { x: 0, y: 0, width: 1, height: 1 },
}

/** Fit a pixel aspect ratio inside a normalized crop, retaining its center. */
export function fitScreenshotCrop(
  crop: ScreenshotEdit["crop"],
  dimensions: { width: number; height: number },
  ratio: number | null,
): ScreenshotEdit["crop"] {
  if (ratio === null) return { ...crop }
  const normalizedRatio = (ratio * dimensions.height) / dimensions.width
  const width = Math.min(crop.width, crop.height * normalizedRatio)
  const height = width / normalizedRatio
  return {
    x: crop.x + (crop.width - width) / 2,
    y: crop.y + (crop.height - height) / 2,
    width,
    height,
  }
}

/** Move a normalized crop without letting it leave the image. */
export function moveScreenshotCrop(
  crop: ScreenshotEdit["crop"],
  dx: number,
  dy: number,
): ScreenshotEdit["crop"] {
  return {
    ...crop,
    x: Math.max(0, Math.min(1 - crop.width, crop.x + dx)),
    y: Math.max(0, Math.min(1 - crop.height, crop.y + dy)),
  }
}

export const CROP_HANDLE_NAMES = [
  "n",
  "s",
  "e",
  "w",
  "nw",
  "ne",
  "sw",
  "se",
] as const
export type CropHandle = (typeof CROP_HANDLE_NAMES)[number]

/** Resize from an edge or corner. Keep the opposite edge or corner fixed. */
export function resizeScreenshotCrop(
  crop: ScreenshotEdit["crop"],
  handle: CropHandle,
  dx: number,
  dy: number,
  dimensions: { width: number; height: number },
  ratio: number | null,
): ScreenshotEdit["crop"] {
  const horizontal = handle.includes("w") ? -1 : handle.includes("e") ? 1 : 0
  const vertical = handle.includes("n") ? -1 : handle.includes("s") ? 1 : 0
  const anchorX = crop.x + (crop.width * (1 - horizontal)) / 2
  const anchorY = crop.y + (crop.height * (1 - vertical)) / 2
  const maxWidth = horizontal
    ? horizontal > 0
      ? 1 - anchorX
      : anchorX
    : 2 * Math.min(anchorX, 1 - anchorX)
  const maxHeight = vertical
    ? vertical > 0
      ? 1 - anchorY
      : anchorY
    : 2 * Math.min(anchorY, 1 - anchorY)
  let width = Math.max(0.01, crop.width + horizontal * dx)
  let height = Math.max(0.01, crop.height + vertical * dy)
  if (ratio !== null) {
    const normalizedRatio = (ratio * dimensions.height) / dimensions.width
    if (
      horizontal &&
      (!vertical || Math.abs(dx) >= Math.abs(dy * normalizedRatio))
    ) {
      height = width / normalizedRatio
    } else {
      width = height * normalizedRatio
    }
    const scale = Math.min(1, maxWidth / width, maxHeight / height)
    width *= scale
    height *= scale
  } else {
    width = Math.min(width, maxWidth)
    height = Math.min(height, maxHeight)
  }
  return {
    x: anchorX - (width * (1 - horizontal)) / 2,
    y: anchorY - (height * (1 - vertical)) / 2,
    width,
    height,
  }
}

/** Whether the crop still covers the whole image. */
export function isFullScreenshotCrop(crop: ScreenshotEdit["crop"]): boolean {
  return crop.x === 0 && crop.y === 0 && crop.width === 1 && crop.height === 1
}

/** Whether an edit leaves the image as it is, so exporting it is pointless. */
export function isNeutralScreenshotEdit(edit: ScreenshotEdit): boolean {
  return (
    edit.rotation % 360 === 0 &&
    !edit.flipX &&
    !edit.flipY &&
    isFullScreenshotCrop(edit.crop)
  )
}

/** Return whether a pointer can move an existing crop at this position. */
export function canMoveScreenshotCropAt(
  crop: ScreenshotEdit["crop"],
  x: number,
  y: number,
): boolean {
  return (
    !isFullScreenshotCrop(crop) &&
    x >= crop.x &&
    x <= crop.x + crop.width &&
    y >= crop.y &&
    y <= crop.y + crop.height
  )
}

export function screenshotDimensions(
  width: number,
  height: number,
  rotation: number,
) {
  const angle = (rotation * Math.PI) / 180
  return {
    width: Math.ceil(
      Math.abs(width * Math.cos(angle)) +
        Math.abs(height * Math.sin(angle)) -
        1e-8,
    ),
    height: Math.ceil(
      Math.abs(width * Math.sin(angle)) +
        Math.abs(height * Math.cos(angle)) -
        1e-8,
    ),
  }
}

export function drawScreenshot(
  canvas: HTMLCanvasElement,
  image: ImageBitmap,
  edit: ScreenshotEdit,
  maxDimension = Infinity,
) {
  const dimensions = screenshotDimensions(
    image.width,
    image.height,
    edit.rotation,
  )
  const scale = Math.min(
    1,
    maxDimension / Math.max(dimensions.width, dimensions.height),
  )
  canvas.width = Math.max(1, Math.round(dimensions.width * scale))
  canvas.height = Math.max(1, Math.round(dimensions.height * scale))
  const context = canvas.getContext("2d")
  if (!context) throw new Error(t("Image editing is unavailable"))
  context.translate(canvas.width / 2, canvas.height / 2)
  context.scale(edit.flipX ? -1 : 1, edit.flipY ? -1 : 1)
  context.rotate((edit.rotation * Math.PI) / 180)
  context.scale(scale, scale)
  context.drawImage(image, -image.width / 2, -image.height / 2)
}

/** Preview and export share the same transform; crop coordinates refer to the rotated image. */
export async function exportScreenshot(
  file: File,
  edit: ScreenshotEdit,
  uploadLimits?: UploadLimits,
): Promise<File> {
  const limits = uploadLimits ?? (await api.getInstance()).uploadLimits
  const image = await createImageBitmap(file)
  try {
    const dimensions = screenshotDimensions(
      image.width,
      image.height,
      edit.rotation,
    )
    if (dimensions.width * dimensions.height > limits.screenshotMaxPixels)
      throw new Error(t("Rotated image dimensions are too large"))
    const canvas = document.createElement("canvas")
    drawScreenshot(canvas, image, edit)
    const { crop } = edit
    let output = canvas
    if (!isFullScreenshotCrop(crop)) {
      // Crop after rotating. Clipping during rotation changes edge sampling.
      output = document.createElement("canvas")
      const x = Math.round(crop.x * canvas.width)
      const y = Math.round(crop.y * canvas.height)
      output.width = Math.max(
        1,
        Math.min(canvas.width - x, Math.round(crop.width * canvas.width)),
      )
      output.height = Math.max(
        1,
        Math.min(canvas.height - y, Math.round(crop.height * canvas.height)),
      )
      const context = output.getContext("2d")
      if (!context) throw new Error(t("Image editing is unavailable"))
      context.drawImage(canvas, -x, -y)
      canvas.width = canvas.height = 0
    }
    const blob = await new Promise<Blob | null>((resolve) =>
      output.toBlob(resolve, "image/png"),
    )
    output.width = output.height = 0
    if (!blob) throw new Error(t("Could not export screenshot"))
    if (blob.size > limits.screenshotMaxBytes)
      throw new Error(
        t("Screenshot exceeds {limit}", {
          limit: formatBytes(limits.screenshotMaxBytes),
        }),
      )
    return new File([blob], file.name.replace(/\.[^.]+$/, "") + ".png", {
      type: "image/png",
    })
  } finally {
    image.close()
  }
}
