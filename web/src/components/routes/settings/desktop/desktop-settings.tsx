import {
  type Component,
  createMemo,
  createSignal,
  onSettled,
  Show,
} from "solid-js"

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
import { Button } from "@/ui/components/button"
import { LoadingState } from "@/ui/components/loading-state"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import { toast } from "@/ui/lib/toast"

import { SettingsSections, SettingsSubsection } from "../settings-panel"
import { useSettingsSaveBar } from "../settings-save-context"
import { AudioSettings } from "./audio-settings"
import { CaptureSettings } from "./capture-settings"
import { QualitySettings } from "./quality-settings"

export const DesktopCapturePanel = recorderPanel(CaptureSettings)
export const DesktopQualityPanel = recorderPanel(QualitySettings)
export const DesktopAudioPanel = recorderPanel(AudioSettings)

function recorderPanel(Panel: Component<RecorderForm>) {
  return function RecorderPanel() {
    return (
      <Show when={desktopSettings()} keyed>
        {(host) => <Preferences recording={host.recording} Panel={Panel} />}
      </Show>
    )
  }
}

export interface RecorderForm {
  recording: DesktopRecording
  settings: RecordingSettings
  status: RecordingStatus | null
  edit: (changes: Partial<RecordingSettings>) => void
  folderSelected: (folder: string) => void
  restart: () => Promise<void>
}

function Preferences(props: {
  recording: DesktopRecording
  Panel: Component<RecorderForm>
}) {
  const { recording } = props
  const [saved, setSaved] = createSignal<RecordingSettings | null>(null)
  const [edits, setEdits] = createSignal<Partial<RecordingSettings>>({})
  const [saving, setSaving] = createSignal(false)
  const [failure, setFailure] = createSignal<string | null>(null)
  const [status, setStatus] = createSignal<RecordingStatus | null>(null)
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

  return (
    <Show
      when={draft()}
      fallback={
        <Show when={failure()} fallback={<LoadingState variant="panel" />}>
          <LoadErrorCallout message={failure()} onRetry={load} />
        </Show>
      }
    >
      {(settings) => (
        <fieldset disabled={saving()} class="@container min-w-0">
          <SettingsSections class="gap-4! @lg:gap-6! [&>section]:gap-3">
            <props.Panel
              recording={recording}
              settings={settings()}
              status={status()}
              edit={edit}
              folderSelected={(outputFolder) =>
                setSaved((base) => base && { ...base, outputFolder })
              }
              restart={async () => {
                setStatus(await recording.restartBackend())
              }}
            />
          </SettingsSections>
        </fieldset>
      )}
    </Show>
  )
}

export function DesktopAppPanel() {
  return (
    <Show when={desktopSettings()} keyed>
      {(host) => (
        <SettingsSections>
          <SettingsSubsection id="device" title={t("This computer")}>
            <SettingRows>
              <Show when={typeof host.openConnect === "function"}>
                <SettingRow
                  class="py-2.5"
                  title={t("Connected server")}
                  description={
                    <span class="break-all">{window.location.origin}</span>
                  }
                >
                  <Button
                    type="button"
                    variant="secondary"
                    onClick={() =>
                      host
                        .openConnect()
                        .catch((cause) => toast.error(errorMessage(cause)))
                    }
                  >
                    {t("Switch server")}
                  </Button>
                </SettingRow>
              </Show>
              <AutostartRow host={host} />
              <Show when={typeof host.openLogsFolder === "function"}>
                <SettingRow class="py-2.5" title={t("Desktop logs")}>
                  <Button
                    type="button"
                    variant="secondary"
                    onClick={() =>
                      host
                        .openLogsFolder()
                        .catch((cause) => toast.error(errorMessage(cause)))
                    }
                  >
                    {t("Open logs")}
                  </Button>
                </SettingRow>
              </Show>
            </SettingRows>
          </SettingsSubsection>
        </SettingsSections>
      )}
    </Show>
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
      <SettingRow class="py-2.5" title={t("Start Alloy when I sign in")}>
        <Switch
          disabled={busy()}
          checked={state()?.enabled ?? false}
          onCheckedChange={change}
        />
      </SettingRow>
    </Show>
  )
}
