import { createSignal, type Accessor } from "solid-js"

import { createLocalStorageDriver } from "@/ui/lib/local-storage"

type PlayerVolumeState = {
  volume: number
  muted: boolean
}

const STORAGE_KEY = "funkbild.player-volume"
const PERSIST_INTERVAL_MS = 200
const storage = createLocalStorageDriver(
  STORAGE_KEY,
  (value): PlayerVolumeState =>
    isPlayerVolume(value)
      ? normalizePlayerVolume(value)
      : { volume: 1, muted: false },
)

// Event handlers see changes immediately. Rendering follows the signal.
let state = storage.read()
const [volumeSignal, setVolumeSignal] = createSignal(state)
let persistTimer: number | null = null
let lastPersistedAt = 0
let listeningToWindow = false

/** The shared volume preference, following other players and tabs. */
export function usePlayerVolume(): Accessor<PlayerVolumeState> {
  if (!listeningToWindow) {
    listeningToWindow = true
    window.addEventListener("pagehide", flushPlayerVolume)
    window.addEventListener("storage", (event) => {
      if (event.key !== STORAGE_KEY) return
      cancelPersistence()
      update(storage.refresh())
    })
  }
  return volumeSignal
}

export function readPlayerVolume(): PlayerVolumeState {
  return state
}

export function applyPlayerVolume(element: HTMLVideoElement, value = state) {
  element.volume = value.volume
  element.muted = value.muted
}

function update(next: PlayerVolumeState): boolean {
  if (next.volume === state.volume && next.muted === state.muted) return false
  state = next
  setVolumeSignal(next)
  return true
}

export function writePlayerVolume(next: PlayerVolumeState): void {
  if (!update(normalizePlayerVolume(next)) || persistTimer !== null) return
  persistTimer = window.setTimeout(
    flushPlayerVolume,
    Math.max(0, PERSIST_INTERVAL_MS - (Date.now() - lastPersistedAt)),
  )
}

function cancelPersistence(): void {
  if (persistTimer !== null) window.clearTimeout(persistTimer)
  persistTimer = null
  lastPersistedAt = Date.now()
}

export function flushPlayerVolume(): void {
  if (persistTimer === null) return
  cancelPersistence()
  storage.write(state)
}

function isPlayerVolume(value: unknown): value is PlayerVolumeState {
  if (typeof value !== "object" || value === null) return false
  if (!("volume" in value) || !("muted" in value)) return false
  return (
    typeof value.volume === "number" &&
    Number.isFinite(value.volume) &&
    typeof value.muted === "boolean"
  )
}

function normalizePlayerVolume(value: PlayerVolumeState): PlayerVolumeState {
  return {
    volume: Math.max(0, Math.min(1, value.volume)),
    muted: value.muted,
  }
}
