type QueueItemStatus =
  | "preparing"
  | "uploading"
  | "queued"
  | "published"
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
  /** Picks the placeholder's waves while there is no thumbnail. */
  seed: string
  thumbUrl?: string | null
  /** Resized copies of a server `thumbUrl`, for a responsive `<img>`. */
  thumbSrcSet?: string | null
  thumbBlurHash?: string | null
  onCancel?: () => void
  onOpen?: () => void
  onCopyLink?: () => Promise<void>
  onRetry?: () => void
  onDismiss?: () => void
}
