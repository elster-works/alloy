import { useNavigate } from "@solidjs/router"
import { createSignal, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import { desktopLibrary, desktopSettings } from "@/lib/desktop/active"
import type { DesktopRecording } from "@/lib/desktop/bridge"
import type { RecordingStatus } from "@/lib/desktop/recording"
import { useOpenSettings } from "@/lib/use-open-settings"
import { AppSidebarItem, AppSidebarItemIcon } from "@/ui/components/app-sidebar"
import { toast } from "@/ui/lib/toast"

export function recorderLabel(status: RecordingStatus | null): string {
  if (!status || status.backend !== "ready") return t("Recorder unavailable")
  return status.replayActive ? t("Recording") : t("Recorder idle")
}

/** Listen once per desktop window, including on hosts with only a local library. */
export function RecordingActivity(props: { recording: DesktopRecording }) {
  const openSettings = useOpenSettings("desktop")
  const preferences = desktopSettings()
  const navigate = useNavigate()
  const [status, setStatus] = createSignal<RecordingStatus | null>(null)
  onSettled(() => {
    const { recording } = props
    const unsubscribeTray = preferences?.onOpenSettings?.(openSettings)
    let pending = true
    const unsubscribe = recording.onEvent?.((event) => {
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
  const target = () => {
    const current = status()
    if (current?.backend !== "ready" || !current.replayActive) return null
    return current.activeGame?.trim() || current.activeDisplay?.name.trim()
  }
  const label = () =>
    [recorderLabel(status()), target()].filter(Boolean).join(" · ")
  return (
    <AppSidebarItem
      class="h-12 px-2"
      aria-haspopup="dialog"
      title={t("Recording settings") + ", " + label()}
      onClick={openSettings}
    >
      <AppSidebarItemIcon class="size-8">
        <span
          class={[
            "size-2 rounded-full",
            status()?.backend !== "ready"
              ? "bg-warning"
              : status()?.replayActive
                ? "bg-live ring-live-soft ring-4"
                : "bg-foreground-faint",
          ]}
        />
      </AppSidebarItemIcon>
      <span class="flex min-w-0 flex-1 flex-col">
        <span class="text-foreground text-sm leading-5 font-medium">
          {recorderLabel(status())}
        </span>
        <Show when={target()}>
          {(name) => (
            <span
              class="text-foreground-dim truncate text-xs leading-4"
              dir="auto"
            >
              {name()}
            </span>
          )}
        </Show>
      </span>
    </AppSidebarItem>
  )
}
