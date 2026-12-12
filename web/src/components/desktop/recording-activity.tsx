import { useNavigate } from "@solidjs/router"
import { createSignal, onSettled } from "solid-js"

import { t } from "@/i18n"
import { desktopLibrary, desktopSettings } from "@/lib/desktop/active"
import type { DesktopRecording } from "@/lib/desktop/bridge"
import type { RecordingStatus } from "@/lib/desktop/recording"
import { useOpenSettings } from "@/lib/use-open-settings"
import { toast } from "@/ui/lib/toast"

export function recorderLabel(status: RecordingStatus | null): string {
  if (!status || status.backend !== "ready") return t("Recorder unavailable")
  return status.replayActive ? t("Recording") : t("Recorder idle")
}

/** The header, settings and tray all belong to the same server window. */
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
  return (
    <button
      type="button"
      class="text-foreground-muted hover:bg-surface-raised hover:text-foreground focus-visible:ring-ring flex h-9 items-center gap-2 rounded-lg px-2.5 text-sm font-medium whitespace-nowrap focus-visible:ring-2"
      title={t("Recording settings")}
      aria-label={t("Recording settings") + ", " + recorderLabel(status())}
      onClick={openSettings}
    >
      <span
        class={[
          "size-2 rounded-full",
          status()?.backend !== "ready"
            ? "bg-warning"
            : status()?.replayActive
              ? "bg-live"
              : "bg-foreground-faint",
        ]}
      />
      <span class="max-lg:sr-only">{recorderLabel(status())}</span>
    </button>
  )
}
