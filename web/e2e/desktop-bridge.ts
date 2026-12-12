import type { Page } from "@playwright/test"

// Emulate the preload only. Both the UI and the API run their production code.
export async function installBridge(page: Page, loopback: string) {
  await page.addInitScript((origin) => {
    const sound = { enabled: true, volume: 80, path: "" }
    let status = {
      backend: "ready",
      replayActive: true,
      activeGame: "Avalanche",
      activeGameDetail: {
        name: "Avalanche",
        iconUrl:
          "data:image/svg+xml;base64," +
          btoa(
            '<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32">' +
              '<rect width="32" height="32" rx="6" fill="#0756b5"/>' +
              '<path d="M1 27 13 5l8 14 4-6 7 14Z" fill="#94dbff"/>' +
              '<path d="m3 24 10-19 8 14-8-6-3 6Z" fill="white"/></svg>',
          ),
      },
      availableGpus: ["adapter:0:NVIDIA GeForce RTX 4070"],
      availableCodecs: ["h264", "hevc", "av1"],
      availableAudioDevices: [
        { id: "output", kind: "output", label: "Speakers" },
        { id: "mic", kind: "input", label: "Microphone" },
      ],
      availableAudioApplications: [],
    }
    let settings = {
      enabled: true,
      captureMode: "game",
      selectedDisplayId: "",
      allowedGames: [],
      deniedGames: [],
      audioMode: "devices",
      audioDevices: [
        {
          id: "output",
          kind: "output",
          label: "Speakers",
          enabled: true,
          volume: 95,
        },
      ],
      audioApplications: [],
      encoder: "hardware",
      gpu: "auto",
      codec: "h264",
      qualityProfile: "standard",
      resolution: "1080p",
      fps: 60,
      bitrate: "15",
      customQuality: { resolution: "source", fps: 30, bitrate: "auto" },
      replayBufferSeconds: 30,
      bufferStorage: "memory",
      outputFolder: "/home/alice/Videos/Alloy",
      hotkeys: { clip: "F8", screenshot: "F9" },
      notificationSounds: { replayBufferStarted: sound, clipSaved: sound },
      extraSetting: "retained",
    }
    const url = (kind: string, id: string) =>
      origin + "/" + kind + "/" + id + "?token=local-only"
    const capture = (id: string, title: string) => ({
      id,
      title,
      kind: id.includes("still") ? "screenshot" : "replay",
      fileName: title,
      mediaUrl: url("media", id),
      thumbnailUrl: url("thumbnail", id),
      gameName: "Avalanche",
      sizeBytes: 24000,
      durationMs: id.includes("still") ? null : 3000,
      createdAt: new Date().toISOString(),
      trimStartMs: id === "desktop_replay" ? 500 : null,
      trimEndMs: id === "desktop_replay" ? 2500 : null,
      description: null,
      tags: null,
    })
    let items = [
      capture("desktop_still", "At the summit"),
      capture("desktop_replay", "Downhill run"),
    ]
    const listeners = new Set<(event: unknown) => void>()
    function emit(event: unknown) {
      for (const listener of listeners) listener(event)
    }
    function mark(key: string, value = "true") {
      document.documentElement.dataset[key] = value
    }
    window.addEventListener("alloy:test-status", (event) => {
      if (!(event instanceof CustomEvent)) return
      status = { ...status, ...event.detail }
      emit({ type: "status", status })
    })
    window.addEventListener("alloy:test-capture", () => {
      items.unshift(capture("latest_still", "New capture"))
      emit({ type: "capture-ready", status })
    })
    const recording = {
      onEvent(listener: (event: unknown) => void) {
        listeners.add(listener)
        return () => listeners.delete(listener)
      },
      async listDisplays() {
        return [
          {
            id: "display1",
            name: "Monitor 1",
            width: 1920,
            height: 1080,
            primary: true,
          },
        ]
      },
      async listGameProcesses() {
        return [
          { id: "av", name: "Avalanche", executable: "av.exe", processId: 7 },
        ]
      },
      async getSettings() {
        return structuredClone(settings)
      },
      async setSettings(next: typeof settings) {
        settings = next
        mark("saved", JSON.stringify(settings))
        emit({ type: "settings", settings })
        return settings
      },
      async getStatus() {
        return status
      },
      async restartBackend() {
        mark("restarted")
        return status
      },
      async getShortcuts() {
        return { supported: false, shortcuts: [] }
      },
      async getStorageInfo() {
        return {
          outputFolder: settings.outputFolder,
          totalBytes: 512 * 1024 ** 3,
          availableBytes: 168 * 1024 ** 3,
          clipsBytes: 24 * 1024 ** 3,
        }
      },
      async selectOutputFolder() {
        settings = { ...settings, outputFolder: "/home/alice/Captures" }
        emit({ type: "settings", settings })
        return settings.outputFolder
      },
      async listNotificationSounds() {
        return [{ name: "Bell", path: "Bell.wav" }]
      },
      async previewNotificationSound(event: string) {
        mark("previewed", event)
      },
      async openNotificationSoundsFolder() {
        mark("sounds")
      },
      async getLibrary() {
        return {
          items: structuredClone(items),
          outputFolder: settings.outputFolder,
        }
      },
      async revealLibraryCapture(id: string) {
        mark("revealed", id)
      },
      async deleteLibraryCapture(id: string) {
        items = items.filter((entry) => entry.id !== id)
      },
      async updateLibraryCapture(patch: { id: string; title: string }) {
        items = items.map((item) =>
          item.id === patch.id ? { ...item, title: patch.title } : item,
        )
        return { id: patch.id }
      },
      async importLibraryFile() {
        return {
          id: "stage",
          title: "New screenshot",
          fileName: "new.png",
          sizeBytes: 500,
        }
      },
      async discardStagedLibraryImport(id: string) {
        mark("discarded", id)
      },
      async commitStagedLibraryImport(patch: { title: string }) {
        items.push(capture("imported_still", patch.title))
        return { id: "imported_still" }
      },
      async exportLibraryCapture(request: unknown) {
        mark("exported", JSON.stringify(request))
        return {
          id: "exported_clip",
          mediaUrl: url("export", "exported_clip"),
          contentType: "video/mp4",
          fileName: "test.mp4",
        }
      },
      async releaseLibraryExport(id: string) {
        mark("released", id)
      },
      async downloadClip(job: { title: string; clipId: string }) {
        mark("download", job.clipId)
        const result = { ...job, status: "completed" }
        items.push(capture("download_still", job.title))
        emit({ type: "library-download", download: result })
        return result
      },
    }
    Object.defineProperty(window, "alloyDesktop", {
      value: {
        recording,
        autostart: {
          async getState() {
            return { supported: true, enabled: false }
          },
          async setEnabled(enabled: boolean) {
            mark("autostart", String(enabled))
            return { supported: true, enabled }
          },
        },
        async openLogsFolder() {
          mark("logs")
        },
        async openConnect() {
          mark("connected")
        },
        async minimizeWindow() {
          mark("minimized")
        },
        async toggleMaximizeWindow() {
          mark("maximized")
        },
        async closeWindow() {
          mark("hidden")
        },
        onOpenSettings(listener: () => void) {
          window.addEventListener("alloy:open-settings", listener)
          return () =>
            window.removeEventListener("alloy:open-settings", listener)
        },
      },
    })
  }, loopback)
}
