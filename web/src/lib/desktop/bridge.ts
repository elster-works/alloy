import type { DesktopLibrary, LibraryDownload } from "./library"
import type {
  RecordingSettings,
  RecordingStatus,
  RecordingDisplay,
  GameProcess,
  Shortcuts,
  Sound,
} from "./recording"

/**
 * Methods exposed by alloy-desktop to its top-level server window. Check
 * capabilities where they are used so independently released clients can
 * offer just the features they implement.
 */
export interface DesktopBridge {
  minimizeWindow(): Promise<void>
  toggleMaximizeWindow(): Promise<void>
  closeWindow(): Promise<void>
  openConnect(): Promise<void>
  onOpenSettings(listener: () => void): () => void
  openLogsFolder(): Promise<void>
  recording: DesktopRecording
  autostart: {
    getState(): Promise<Autostart>
    setEnabled(enabled: boolean): Promise<Autostart>
  }
}

export interface Autostart {
  supported: boolean
  enabled: boolean
}

export type RecordingEvent =
  | { type: "settings"; settings: RecordingSettings }
  | {
      type: "status" | "replay-buffer-started" | "capture-ready"
      status: RecordingStatus
    }
  | { type: "shortcuts"; state: Shortcuts }
  | { type: "library-download"; download: LibraryDownload }
  | { type: "audio-levels" }

export interface DesktopRecording extends DesktopLibrary {
  getSettings(): Promise<RecordingSettings>
  setSettings(settings: RecordingSettings): Promise<RecordingSettings>
  getStatus(): Promise<RecordingStatus>
  restartBackend(): Promise<RecordingStatus>
  getStorageInfo(): Promise<{
    outputFolder: string
    totalBytes: number
    availableBytes: number
    clipsBytes: number
  }>
  selectOutputFolder(): Promise<string | null>
  listDisplays(): Promise<RecordingDisplay[]>
  listGameProcesses(): Promise<GameProcess[]>
  getShortcuts(): Promise<Shortcuts>
  bindShortcuts(): Promise<Shortcuts>
  configureShortcuts(): Promise<void>
  listNotificationSounds(): Promise<{ path: string; name: string }[]>
  previewNotificationSound(event: Sound): Promise<void>
  openNotificationSoundsFolder(): Promise<void>
  onEvent(listener: (event: RecordingEvent) => void): () => void
}

declare global {
  interface Window {
    alloyDesktop?: DesktopBridge
  }
}

export function desktopBridge(): DesktopBridge | null {
  if (typeof window === "undefined" || window.top !== window) return null
  const host = window.alloyDesktop
  if (!host) return null
  return typeof host.openConnect === "function" ||
    typeof host.minimizeWindow === "function" ||
    typeof host.recording?.getSettings === "function" ||
    typeof host.recording?.getLibrary === "function"
    ? host
    : null
}

export function desktopWindow() {
  const host = desktopBridge()
  return host &&
    typeof host.minimizeWindow === "function" &&
    typeof host.toggleMaximizeWindow === "function" &&
    typeof host.closeWindow === "function"
    ? host
    : null
}
