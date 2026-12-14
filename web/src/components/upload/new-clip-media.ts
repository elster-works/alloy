import type { UploadLimits } from "@/api/schema.gen"
import { t } from "@/i18n"
import { getInstanceInfo } from "@/lib/instance-queries"
import { formatBytes } from "@/lib/storage-format"
import { withLoadedVideo } from "@/lib/video-events"

import type { SelectedFile } from "./new-clip-helpers"

type Probe = Pick<SelectedFile, "durationMs" | "width" | "height">

/** The instance's effective upload limits. */
export async function fetchUploadLimits(): Promise<UploadLimits> {
  return (await getInstanceInfo()).uploadLimits
}

export async function probeFile(
  file: File,
): Promise<Omit<SelectedFile, "contentType">> {
  const image =
    file.type.startsWith("image/") || /\.(png|jpe?g|webp)$/i.test(file.name)
  const metadata = image
    ? await probeImage(file)
    : await withLoadedVideo(
        file,
        { preload: "metadata", timeoutMs: 15_000 },
        (video) => {
          const { videoWidth: width, videoHeight: height } = video
          const durationMs = Math.round(video.duration * 1000)
          if (!width || !height || !durationMs)
            throw new Error(t("Could not read video metadata"))
          return { width, height, durationMs }
        },
      )
  return { file, name: file.name, sizeBytes: file.size, ...metadata }
}

async function probeImage(file: File): Promise<Probe> {
  const limits = await fetchUploadLimits()
  if (file.size > limits.screenshotMaxBytes)
    throw new Error(
      t("Screenshot exceeds {limit}", {
        limit: formatBytes(limits.screenshotMaxBytes),
      }),
    )
  const image = await createImageBitmap(file)
  try {
    const { width, height } = image
    if (width * height > limits.screenshotMaxPixels)
      throw new Error(t("Image dimensions are too large"))
    return { durationMs: 0, width, height }
  } finally {
    image.close()
  }
}
