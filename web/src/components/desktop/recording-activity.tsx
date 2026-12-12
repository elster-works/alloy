import { useNavigate } from "@solidjs/router"
import { createMemo, createSignal, Match, onSettled, Switch } from "solid-js"

import { t } from "@/i18n"
import { desktopLibrary, desktopSettings } from "@/lib/desktop/active"
import type { DesktopRecording } from "@/lib/desktop/bridge"
import type {
  RecordingSettings,
  RecordingStatus,
} from "@/lib/desktop/recording"
import { useOpenSettings } from "@/lib/use-open-settings"
import {
  AppSidebarItem,
  AppSidebarItemIcon,
  AppSidebarItemLabel,
} from "@/ui/components/app-sidebar"
import { GameIcon } from "@/ui/components/game-icon"
import { MonitorIcon, RadioIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

function recorderLabel(status: RecordingStatus | null): string {
  if (!status || status.backend !== "ready") return t("Recorder unavailable")
  return status.replayActive ? t("Recording") : t("Recorder idle")
}

function gameName(status: RecordingStatus) {
  return status.activeGame?.trim() || status.activeGameDetail?.name.trim()
}

export function recorderDescription(status: RecordingStatus): string {
  const details = status.message
    ? [status.message]
    : [gameName(status), status.activeDisplay?.name]
  return [recorderLabel(status), ...details].filter(Boolean).join(" · ")
}

// Only use icon sources produced by the native game detector. A local
// filename or an arbitrary URL must never become a request from the page.
function gameArtwork(src: string | null | undefined) {
  if (!src) return null
  return /^data:image\/(png|svg\+xml);base64,/.test(src) ||
    /^https:\/\/cdn\.discordapp\.com\/app-icons\/\d+\/[a-zA-Z0-9_-]+\.png$/.test(
      src,
    )
    ? src
    : null
}

type CaptureMode = RecordingSettings["captureMode"] | "off"

function captureMode(settings: RecordingSettings): CaptureMode {
  return settings.enabled ? settings.captureMode : "off"
}

/** Listen once per desktop window, including on hosts with only a local library. */
export function RecordingActivity(props: { recording: DesktopRecording }) {
  const openSettings = useOpenSettings("desktop")
  const preferences = desktopSettings()
  const navigate = useNavigate()
  const [status, setStatus] = createSignal<RecordingStatus | null>(null)
  const [mode, setMode] = createSignal<CaptureMode | null>(null)
  onSettled(() => {
    const { recording } = props
    const unsubscribeTray = preferences?.onOpenSettings?.(openSettings)
    let pending = true
    const unsubscribe = recording.onEvent?.((event) => {
      if (event.type === "settings") setMode(captureMode(event.settings))
      if ("status" in event) {
        pending = false
        setStatus(event.status)
      }
      if (event.type === "capture-ready" && desktopLibrary()) {
        toast.success(t("Capture saved"), {
          action: {
            label: t("Local captures"),
            onClick: () => navigate("/captures"),
          },
        })
      }
      if (event.type === "library-download") {
        const job = event.download
        const id = "desktop-download-" + job.clipId
        if (job.status === "completed") {
          toast.success(t("Saved to local captures"), {
            id,
            description: job.title,
            action: {
              label: t("View"),
              onClick: () => navigate("/captures"),
            },
          })
        } else if (job.status === "failed") {
          toast.error(t("Download failed"), { id, description: job.error })
        }
      }
    })
    // A live update supersedes even a slow initial read.
    void preferences?.recording
      .getSettings()
      .then((initial) => setMode((latest) => latest ?? captureMode(initial)))
      .catch(() => undefined)
    void preferences?.recording
      .getStatus?.()
      .then((value) => {
        if (pending) setStatus(value)
      })
      .catch(() => undefined)
    return () => {
      pending = false
      unsubscribe?.()
      unsubscribeTray?.()
    }
  })
  if (!preferences) return null
  const item = createMemo(() => {
    if (mode() === "off") return { label: t("Capture off") }
    const current = status()
    if (current?.backend !== "ready") return { label: recorderLabel(current) }
    if (!current.replayActive) {
      return {
        label:
          mode() === "game" && !current.message
            ? t("Waiting for game")
            : recorderLabel(current),
      }
    }
    // Display capture can also report a detected game. Keep the game in
    // the row and include the full capture source in the tooltip.
    const game = gameName(current)
    const display = current.activeDisplay?.name.trim()
    return {
      label: game || display || recorderLabel(current),
      game,
      display,
      artwork: gameArtwork(current.activeGameDetail?.iconUrl),
    }
  })
  return (
    <AppSidebarItem
      aria-haspopup="dialog"
      title={[
        t("Recording settings"),
        (item().game || item().display) && t("Recording"),
        item().label,
        item().game && item().display,
      ]
        .filter(Boolean)
        .join(" · ")}
      onClick={openSettings}
    >
      <AppSidebarItemIcon>
        <Switch fallback={<RadioIcon />}>
          <Match when={item().game}>
            <GameIcon size="lg" name={item().label} src={item().artwork} />
          </Match>
          <Match when={item().display || mode() === "display"}>
            <MonitorIcon />
          </Match>
        </Switch>
      </AppSidebarItemIcon>
      <AppSidebarItemLabel dir="auto">{item().label}</AppSidebarItemLabel>
    </AppSidebarItem>
  )
}
