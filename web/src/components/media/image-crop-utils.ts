import { t } from "@/i18n"

function crop(label: string, outputWidth: number, outputHeight: number) {
  // Banners use a horizontal strip. Square and portrait crops need a taller stage.
  const strip = outputWidth > outputHeight
  return {
    label,
    outputWidth,
    outputHeight,
    aspect: outputWidth / outputHeight,
    strip,
    stageClass: strip ? "aspect-video" : "aspect-[4/3]",
  }
}

// Match the sizes rendered by the server, so the chosen framing survives upload.
export const CROP_CONFIG = {
  avatar: crop(t("Edit avatar"), 512, 512),
  banner: crop(t("Edit banner"), 1500, 375),
  gameHero: crop(t("Edit banner"), 1920, 620),
  gameGrid: crop(t("Edit cover"), 600, 900),
  gameIcon: crop(t("Edit icon"), 512, 512),
}

export type CropMode = keyof typeof CROP_CONFIG
export type Point = { x: number; y: number }
export type Size = { width: number; height: number }
export const MAX_PREVIEW_ZOOM = 4

export function clampZoom(value: number, minimum: number) {
  return Math.min(MAX_PREVIEW_ZOOM, Math.max(minimum, value))
}

// Center the image on an axis with at most half a pixel of travel.
function clampAxis(value: number, min: number, max: number) {
  return max - min <= 0.5
    ? (min + max) / 2
    : Math.min(max, Math.max(min, value))
}

/** The preview, pointer handlers and canvas export all use the same frame.
 * Layout sizes ignore transforms while the dialog is animating. */
export function cropLayout(
  image: HTMLImageElement,
  stage: Size,
  mode: CropMode,
) {
  const { aspect, strip } = CROP_CONFIG[mode]
  const scale = Math.min(
    stage.width / image.naturalWidth,
    stage.height / image.naturalHeight,
  )
  const containedWidth = image.naturalWidth * scale
  const containedHeight = image.naturalHeight * scale
  const maxHeight = Math.min(
    stage.height * (strip ? 0.54 : 0.78),
    containedHeight,
  )
  let width = Math.min(
    stage.width,
    strip ? stage.width : stage.height * 0.78,
    containedWidth,
  )
  let height = width / aspect
  if (height > maxHeight) {
    height = maxHeight
    width = height * aspect
  }
  const x = (stage.width - width) / 2
  const y = (stage.height - height) / 2

  return {
    frame: { x, y, width, height },
    minimumZoom: strip
      ? 1
      : Math.min(1, Math.max(width / containedWidth, height / containedHeight)),
    constrain(zoom: number, next: Point): Point {
      const halfWidth = (containedWidth * zoom) / 2
      const halfHeight = (containedHeight * zoom) / 2
      return {
        x: clampAxis(
          next.x,
          x + width - stage.width / 2 - halfWidth,
          x - stage.width / 2 + halfWidth,
        ),
        y: clampAxis(
          next.y,
          y + height - stage.height / 2 - halfHeight,
          y - stage.height / 2 + halfHeight,
        ),
      }
    },
    place(zoom: number, offset: Point) {
      const width = containedWidth * zoom
      const height = containedHeight * zoom
      return {
        width,
        height,
        left: (stage.width - width) / 2 + offset.x,
        top: (stage.height - height) / 2 + offset.y,
      }
    },
  }
}

type Layout = ReturnType<typeof cropLayout>

export function isCropCovered(
  frame: Layout["frame"],
  image: ReturnType<Layout["place"]>,
) {
  return (
    image.left <= frame.x &&
    image.top <= frame.y &&
    image.left + image.width >= frame.x + frame.width &&
    image.top + image.height >= frame.y + frame.height
  )
}

export function readElementSize(node: HTMLElement | undefined) {
  if (!node || node.clientWidth <= 0 || node.clientHeight <= 0) return null
  return { height: node.clientHeight, width: node.clientWidth }
}

export async function loadImage(src: string): Promise<HTMLImageElement> {
  const image = new Image()
  image.decoding = "async"
  image.src = src
  if (image.decode) await image.decode()
  else {
    await new Promise<void>((resolve, reject) => {
      image.onload = () => resolve()
      image.onerror = () => reject(new Error("Couldn't load image"))
    })
  }
  return image
}

export async function renderCrop(
  image: HTMLImageElement,
  stage: Size,
  mode: CropMode,
  zoom: number,
  offset: Point,
  type: string,
) {
  const { frame, place } = cropLayout(image, stage, mode)
  const placement = place(zoom, offset)
  const scaleX = image.naturalWidth / placement.width
  const scaleY = image.naturalHeight / placement.height
  const { outputWidth, outputHeight } = CROP_CONFIG[mode]
  const canvas = document.createElement("canvas")
  canvas.width = outputWidth
  canvas.height = outputHeight
  const context = canvas.getContext("2d")
  if (!context) throw new Error("Image cropping is not supported")
  context.imageSmoothingEnabled = true
  context.imageSmoothingQuality = "high"
  context.drawImage(
    image,
    (frame.x - placement.left) * scaleX,
    (frame.y - placement.top) * scaleY,
    frame.width * scaleX,
    frame.height * scaleY,
    0,
    0,
    outputWidth,
    outputHeight,
  )

  const output =
    type === "image/png" || type === "image/webp" ? type : "image/jpeg"
  const blob = await new Promise<Blob | null>((resolve) => {
    canvas.toBlob(resolve, output, 0.92)
  })
  if (!blob) throw new Error("Couldn't crop image")
  return blob
}
