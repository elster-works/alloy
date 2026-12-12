import {
  createEffect,
  createMemo,
  createSignal,
  onSettled,
  Show,
} from "solid-js"

import { recorderLabel } from "@/components/desktop/recording-activity"
import { LoadErrorCallout } from "@/components/routes/load-error"
import { t } from "@/i18n"
import { desktopSettings } from "@/lib/desktop/active"
import type {
  Autostart,
  DesktopBridge,
  DesktopRecording,
} from "@/lib/desktop/bridge"
import type {
  RecordingSettings,
  RecordingStatus,
} from "@/lib/desktop/recording"
import { errorMessage } from "@/lib/error-message"
import { formatBytes } from "@/lib/storage-format"
import { Button } from "@/ui/components/button"
import { LoadingState } from "@/ui/components/loading-state"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import { toast } from "@/ui/lib/toast"

import { SettingsSections, SettingsSubsection } from "../settings-panel"
import { useSettingsSaveBar } from "../settings-save-context"
import { AudioSettings, NotificationSettings } from "./audio-settings"
import { CaptureSettings, QualitySettings } from "./capture-settings"
import { ShortcutSettings } from "./shortcut-settings"

export default function DesktopSettings() {
  return (
    <Show when={desktopSettings()} keyed>
      {(host) => <Preferences host={host} />}
    </Show>
  )
}

export interface RecorderForm {
  recording: DesktopRecording
  settings: RecordingSettings
  status: RecordingStatus | null
  edit: (changes: Partial<RecordingSettings>) => void
}

function Preferences(props: { host: DesktopBridge }) {
  const { recording } = props.host
  const [saved, setSaved] = createSignal<RecordingSettings | null>(null)
  const [edits, setEdits] = createSignal<Partial<RecordingSettings>>({})
  const [saving, setSaving] = createSignal(false)
  const [failure, setFailure] = createSignal<string | null>(null)
  const [status, setStatus] = createSignal<RecordingStatus | null>(null)
  const [restarting, setRestarting] = createSignal(false)
  const draft = createMemo(() => {
    const current = saved()
    return current && { ...current, ...edits() }
  })

  // Keep the host's whole settings object, including fields added in newer
  // builds. Tray changes and folder picks update the base under unsaved edits.
  function edit(changes: Partial<RecordingSettings>) {
    const base = saved()
    if (!base || saving()) return
    setEdits((prev) => {
      const next = { ...prev, ...changes }
      // SAFETY: Only patches from these typed controls populate the draft.
      for (const key of Object.keys(next) as (keyof RecordingSettings)[]) {
        if (JSON.stringify(next[key]) === JSON.stringify(base[key]))
          delete next[key]
      }
      return next
    })
  }
  const dirty = () => Object.keys(edits()).length > 0
  useSettingsSaveBar(
    {
      async handleSubmit() {
        const settings = draft()
        if (!settings || saving()) return
        setSaving(true)
        try {
          setSaved(await recording.setSettings(settings))
          setEdits({})
        } finally {
          setSaving(false)
        }
      },
      reset: () => setEdits({}),
    },
    { dirty, saving },
  )

  async function load() {
    setFailure(null)
    try {
      const initial = await recording.getSettings()
      setSaved((latest) => latest ?? initial)
    } catch (cause) {
      if (!saved()) setFailure(errorMessage(cause))
    }
  }

  onSettled(() => {
    const unsubscribe = recording.onEvent?.((event) => {
      if (event.type === "settings") {
        setFailure(null)
        setSaved(event.settings)
      }
      if ("status" in event) setStatus(event.status)
    })
    void load()
    void recording
      .getStatus?.()
      .then((initial) => setStatus((latest) => latest ?? initial))
      .catch(() => undefined)
    return unsubscribe
  })

  async function restart() {
    setRestarting(true)
    try {
      setStatus(await recording.restartBackend())
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setRestarting(false)
    }
  }

  return (
    <Show
      when={draft()}
      fallback={
        <Show when={failure()} fallback={<LoadingState variant="panel" />}>
          <LoadErrorCallout message={failure()} onRetry={load} />
        </Show>
      }
    >
      {(settings) => {
        const form: RecorderForm = {
          recording,
          get settings() {
            return settings()
          },
          get status() {
            return status()
          },
          edit,
        }
        return (
          <fieldset disabled={saving()} class="min-w-0">
            <SettingsSections>
              <SettingsSubsection
                id="recording"
                title={t("Recording settings")}
              >
                <SettingRows>
                  <SettingRow
                    title={t("Replay buffer")}
                    description={t(
                      "Keep a rolling recording so you can save the last moments with a shortcut.",
                    )}
                  >
                    <Switch
                      checked={settings().enabled}
                      onCheckedChange={(enabled) => edit({ enabled })}
                    />
                  </SettingRow>
                  <CaptureSettings {...form} />
                </SettingRows>
              </SettingsSubsection>
              <QualitySettings {...form} />
              <AudioSettings {...form} />
              <Show when={typeof recording.getShortcuts === "function"}>
                <ShortcutSettings {...form} />
              </Show>
              <Show
                when={typeof recording.listNotificationSounds === "function"}
              >
                <NotificationSettings {...form} />
              </Show>
              <SettingsSubsection id="device" title={t("This computer")}>
                <SettingRows>
                  <Show
                    when={typeof recording.selectOutputFolder === "function"}
                  >
                    <FolderRow
                      recording={recording}
                      folder={settings().outputFolder}
                      onSelect={(outputFolder) =>
                        setSaved((base) => base && { ...base, outputFolder })
                      }
                    />
                  </Show>
                  <AutostartRow host={props.host} />
                  <Show when={typeof recording.restartBackend === "function"}>
                    <SettingRow
                      title={recorderLabel(status())}
                      description={
                        status()?.message ??
                        status()?.activeGame ??
                        status()?.activeDisplay?.name
                      }
                    >
                      <Button
                        type="button"
                        variant="secondary"
                        disabled={restarting()}
                        onClick={restart}
                      >
                        {t("Restart recorder")}
                      </Button>
                    </SettingRow>
                  </Show>
                  <Show when={typeof props.host.openLogsFolder === "function"}>
                    <SettingRow title={t("Desktop logs")}>
                      <Button
                        type="button"
                        variant="secondary"
                        onClick={() =>
                          props.host
                            .openLogsFolder()
                            .catch((cause) => toast.error(errorMessage(cause)))
                        }
                      >
                        {t("Open logs")}
                      </Button>
                    </SettingRow>
                  </Show>
                  <Show when={typeof props.host.openConnect === "function"}>
                    <SettingRow
                      title={t("Connected server")}
                      description={window.location.origin}
                    >
                      <Button
                        type="button"
                        variant="secondary"
                        disabled={dirty()}
                        onClick={() =>
                          props.host
                            .openConnect()
                            .catch((cause) => toast.error(errorMessage(cause)))
                        }
                      >
                        {t("Switch server")}
                      </Button>
                    </SettingRow>
                  </Show>
                </SettingRows>
              </SettingsSubsection>
            </SettingsSections>
          </fieldset>
        )
      }}
    </Show>
  )
}

function FolderRow(props: {
  recording: DesktopRecording
  folder: string
  onSelect: (path: string) => void
}) {
  const [info, setInfo] = createSignal<Awaited<
    ReturnType<DesktopRecording["getStorageInfo"]>
  > | null>(null)
  const [picking, setPicking] = createSignal(false)
  createEffect(
    () => props.folder,
    () => {
      let current = true
      setInfo(null)
      void props.recording
        .getStorageInfo?.()
        .then((value) => {
          if (current) setInfo(value)
        })
        .catch(() => undefined)
      return () => {
        current = false
      }
    },
  )
  async function choose() {
    setPicking(true)
    try {
      // The chooser applies the folder in the host immediately.
      const folder = await props.recording.selectOutputFolder()
      if (folder) props.onSelect(folder)
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setPicking(false)
    }
  }
  return (
    <SettingRow
      title={t("Capture folder")}
      description={
        <>
          <span class="block break-all">
            {info()?.outputFolder ?? props.folder}
          </span>
          <Show when={info()}>
            {(space) =>
              t("{used} in captures · {free} free", {
                used: formatBytes(space().clipsBytes),
                free: formatBytes(space().availableBytes),
              })
            }
          </Show>
        </>
      }
    >
      <Button
        type="button"
        variant="secondary"
        disabled={picking()}
        onClick={choose}
      >
        {t("Choose folder")}
      </Button>
    </SettingRow>
  )
}

function AutostartRow(props: { host: DesktopBridge }) {
  const [state, setState] = createSignal<Autostart | null>(null)
  const [busy, setBusy] = createSignal(false)
  onSettled(() => {
    void props.host.autostart
      ?.getState?.()
      .then(setState)
      .catch(() => undefined)
  })
  async function change(enabled: boolean) {
    setBusy(true)
    try {
      setState(await props.host.autostart.setEnabled(enabled))
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Show
      when={
        state()?.supported &&
        typeof props.host.autostart.setEnabled === "function"
      }
    >
      <SettingRow title={t("Start Alloy when I sign in")}>
        <Switch
          disabled={busy()}
          checked={state()?.enabled ?? false}
          onCheckedChange={change}
        />
      </SettingRow>
    </Show>
  )
}
