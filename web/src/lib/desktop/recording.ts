export const RESOLUTIONS = [
  "source",
  "720p",
  "1080p",
  "1440p",
  "2160p",
] as const
export const FRAME_RATES = [30, 60, 120] as const
export const BITRATES = [
  "auto",
  "5",
  "10",
  "15",
  "20",
  "25",
  "30",
  "35",
  "40",
  "45",
  "50",
] as const

interface Quality {
  resolution: (typeof RESOLUTIONS)[number]
  fps: (typeof FRAME_RATES)[number]
  bitrate: (typeof BITRATES)[number]
}

export const PRESETS = {
  low: { resolution: "720p", fps: 30, bitrate: "5" },
  standard: { resolution: "1080p", fps: 60, bitrate: "15" },
  high: { resolution: "1440p", fps: 60, bitrate: "30" },
} satisfies Record<string, Quality>

export interface Game {
  id: string
  name: string
  executable: string | null
  path: string | null
  windowClass?: string | null
  iconUrl?: string | null
}

export interface GameProcess extends Game {
  processId: number
  windowTitle: string | null
}

export interface AudioDevice {
  id: string
  label: string
  kind: "output" | "input"
}

export interface AudioSelection {
  enabled: boolean
  volume: number
}

export interface AudioApplication extends AudioSelection {
  id: string
  name: string
  window: string
  executable: string | null
  iconUrl: string | null
  processId: number | null
}

export type Sound = "replayBufferStarted" | "clipSaved"
export interface RecordingSettings extends Quality {
  enabled: boolean
  captureMode: "game" | "display"
  selectedDisplayId: string
  allowedGames: Game[]
  deniedGames: Game[]
  audioMode: "devices" | "applications"
  audioDevices: (AudioDevice & AudioSelection)[]
  audioApplications: AudioApplication[]
  encoder: "hardware" | "software"
  gpu: string
  codec: "h264" | "hevc" | "av1"
  qualityProfile: keyof typeof PRESETS | "custom"
  customQuality: Quality
  replayBufferSeconds: number
  bufferStorage: "memory" | "disk"
  outputFolder: string
  hotkeys: { screenshot: string; clip: string }
  notificationSounds: Record<Sound, AudioSelection & { path: string }>
}

export interface RecordingDisplay {
  id: string
  name: string
  width: number
  height: number
  primary: boolean
}

export interface RecordingStatus {
  backend: "missing" | "ready" | "error"
  replayActive: boolean
  activeGame: string | null
  activeGameDetail?: Pick<Game, "name" | "iconUrl"> | null
  activeDisplay: RecordingDisplay | null
  availableGpus: string[]
  availableCodecs: RecordingSettings["codec"][]
  availableAudioDevices: AudioDevice[]
  availableAudioApplications: AudioApplication[]
  message: string | null
}

export interface Shortcuts {
  supported: boolean
  binding: boolean
  shortcuts: { id: string; trigger: string }[]
  configurable: boolean
  error: string | null
}
