import type { RenditionPlayback } from "./video-media-engine"

export interface VideoPlayerHandle {
  play(): Promise<void>
  pause(): void
  seek(seconds: number, keepPlaying?: boolean): void
  getCurrentTime(): number
  getDuration(): number
  setVolume(volume: number): void
  setMuted(muted: boolean): void
}

export type QualityOption = {
  id: string
  label: string
  detail?: string
}

export type VideoMouseEvent = MouseEvent & {
  currentTarget: HTMLVideoElement
  target: Element
}

export interface VideoPlayerProps {
  src: string | File
  /** Rendition config for sources with committed tiers; src stays the fallback. */
  renditionPlayback?: RenditionPlayback | null
  poster?: string
  /** Width candidates of the poster; `poster` stays the fallback. */
  posterSrcSet?: string
  /** Layout width hint for `posterSrcSet`. */
  posterSizes?: string
  posterBlurHash?: string | null
  fallbackSeed?: string | number
  aspectRatio?: number
  sourceIdentity?: string
  controls?: boolean
  autoPlay?: boolean
  /** Initial position in seconds. */
  initialTime?: number
  class?: string
  maxDisplayHeight?: string
  /** Stable duration in seconds, available before metadata loads. */
  durationHint?: number
  /**
   * Receives the player's imperative handle once it is mounted, and null
   * when it unmounts (or its element is replaced).
   */
  playerRef?: (handle: VideoPlayerHandle | null) => void
  onTimeUpdate?: (seconds: number) => void
  onPlayingChange?: (playing: boolean) => void
  onVideoClick?: (event: VideoMouseEvent) => void
  onPlaybackError?: (message: string) => void
  onPlayThreshold?: () => void
  onFrameReady?: () => void
  onEnded?: () => void
  chromeSize?: "default" | "compact"
  qualityOptions?: QualityOption[]
  selectedQualityId?: string
  onSelectQuality?: (qualityId: string) => void
  enableHorizontalSeekShortcuts?: boolean
}
