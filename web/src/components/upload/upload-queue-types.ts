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
  /** Hue 0-360, retained for thumbnail placeholders where needed. */
  hue: number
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
