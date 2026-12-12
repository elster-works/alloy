import type { ClipPrivacy } from "@/api/schema.gen"
import { t } from "@/i18n"
import {
  ACCEPTED_MEDIA_CONTENT_TYPES,
  type AcceptedMediaContentType,
} from "@/lib/contracts"

import { probeFile } from "./new-clip-media"

/** Metadata derived from a real File for display in the library editor. */
export interface SelectedFile {
  /** Only editable text crosses from local captures. Never retain a host URL or path. */
  localDraft?: { title: string; description: string; tags: string[] }
  /** The actual File the parent will upload. */
  file: File
  contentType: AcceptedMediaContentType
  name: string
  /** ms — for the server's `createClip` body and the trim UI. */
  durationMs: number
  width: number
  height: number
  sizeBytes: number
}

type Visibility = ClipPrivacy

export interface PublishPayload {
  file: File
  /** Canonical server-accepted MIME — see `SelectedFile.contentType`. */
  contentType: AcceptedMediaContentType
  title: string
  description: string | null
  gameId: string | null
  privacy: Visibility
  width: number
  height: number
  durationMs: number
  sizeBytes: number
  /**
   * Kept source range in the uploaded file's timeline; the server derives
   * the cut at ingest. Absent when the whole file is kept.
   */
  trimStartMs?: number
  trimEndMs?: number
  mentionedUserIds: string[]
  /** Bare, canonical hashtags for the clip. */
  tags: string[]
}

export interface DeferredPublishPayload {
  kind: "deferred"
  title: string
  sizeBytes: number
  thumbUrl: string | null
  thumbBlurHash: string | null
  prepare: (signal: AbortSignal) => Promise<PublishPayload>
}

export type PublishClipInput = PublishPayload | DeferredPublishPayload

export function isDeferredPublishPayload(
  input: PublishClipInput,
): input is DeferredPublishPayload {
  return "kind" in input && input.kind === "deferred"
}

const ACCEPTED_CLIP_CONTENT_TYPE_SET = new Set<string>(
  ACCEPTED_MEDIA_CONTENT_TYPES,
)

const FALLBACK_CLIP_CONTENT_TYPE = ACCEPTED_MEDIA_CONTENT_TYPES[0]

const EXTENSION_CONTENT_TYPE_ALIASES = {
  mp4: FALLBACK_CLIP_CONTENT_TYPE,
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  webp: "image/webp",
} satisfies Record<string, AcceptedMediaContentType>

const ACCEPTED_CLIP_EXTENSIONS = Object.keys(
  EXTENSION_CONTENT_TYPE_ALIASES,
).map((extension) => `.${extension}`)

export const ACCEPT_LIST = [
  ...ACCEPTED_MEDIA_CONTENT_TYPES,
  ...ACCEPTED_CLIP_EXTENSIONS,
].join(",")

function isAcceptedContentType(
  value: string,
): value is AcceptedMediaContentType {
  return ACCEPTED_CLIP_CONTENT_TYPE_SET.has(value)
}

function isAcceptedClipExtension(
  extension: string,
): extension is keyof typeof EXTENSION_CONTENT_TYPE_ALIASES {
  return Object.hasOwn(EXTENSION_CONTENT_TYPE_ALIASES, extension)
}

function resolveContentType(file: File): AcceptedMediaContentType | null {
  const contentType = file.type.toLowerCase()
  if (isAcceptedContentType(contentType)) return contentType

  const ext = file.name.split(".").pop()?.toLowerCase() ?? ""
  return isAcceptedClipExtension(ext)
    ? EXTENSION_CONTENT_TYPE_ALIASES[ext]
    : null
}

/**
 * Content-type/extension gate plus a `<video>`-element metadata probe. The
 * probe doubles as validation: a file the browser cannot demux is rejected
 * here, and deeper codec/stream checks happen server-side when the media run
 * ffprobes the ingested source.
 */
export async function prepareSelectedClipFile(
  file: File,
): Promise<SelectedFile> {
  const contentType = resolveContentType(file)
  if (!contentType)
    throw new Error(t("Choose an MP4 video or a PNG, JPEG, or WebP image."))
  const meta = await probeFile(file)
  return { ...meta, contentType }
}

export function stripExtension(filename: string): string {
  const idx = filename.lastIndexOf(".")
  return idx > 0 ? filename.slice(0, idx) : filename
}
