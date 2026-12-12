export interface VideoPlayerHandle {
  play(): Promise<void>
  pause(): void
  seek(seconds: number, keepPlaying?: boolean): void
  getCurrentTime(): number
  getDuration(): number
  setVolume(volume: number): void
  setMuted(muted: boolean): void
  setPlaybackRate(rate: number): void
}

export type QualityOption = {
  id: string
  label: string
  detail?: string
}

/** Range in the underlying media that maps to player time zero and duration. */
export interface MediaPlaybackRange {
  start: number
  end: number
}

export type VideoMouseEvent = MouseEvent & {
  currentTarget: HTMLVideoElement
  target: Element
}

export type SharedPlayerProps = {
  /** Exclude ambient cookies when playing local desktop media. */
  anonymousMedia?: boolean
  class?: string
  maxDisplayHeight?: string
  /** Stable duration of the player's zero-based timeline, in seconds. */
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
  shortcutBounds?: {
    start: number
    end: number
  }
  qualityOptions?: QualityOption[]
  selectedQualityId?: string
  onSelectQuality?: (qualityId: string) => void
  enableHorizontalSeekShortcuts?: boolean
}
