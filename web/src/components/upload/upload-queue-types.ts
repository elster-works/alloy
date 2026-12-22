import type { ClipPrivacy } from "@/api/schema.gen"

type QueueItemStatus =
  | "preparing"
  | "uploading"
  | "queued"
  | "finished"
  | "failed"

export interface QueueItem {
  id: string
  title: string
  /** Coarse phase for the upload center's aggregate label. */
  phase: "upload" | "processing"
  status: QueueItemStatus
  /** Percent complete, or null until there is a meaningful measurement. */
  progress: number | null
  label: string
  detail?: string
  /** Who can see a finished clip. */
  privacy?: ClipPrivacy
  /** Picks the placeholder's waves while there is no thumbnail. */
  seed: string
  thumbUrl?: string | null
  /** Resized copies of a server `thumbUrl`, for a responsive `<img>`. */
  thumbSrcSet?: string | null
  thumbBlurHash?: string | null
  /** Stops the transfer. Only offered while there is one. */
  onCancel?: () => void
  onOpen?: () => void
  onCopyLink?: () => Promise<void>
  onRetry?: () => void
  /** Takes the row out of the queue and leaves a saved clip alone. */
  onDismiss?: () => void
  /** Deletes the saved clip, once the user confirmed it. Rejects on failure. */
  onDelete?: () => Promise<void>
}
