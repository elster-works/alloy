import { createMemo, createSignal, For, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import type {
  AudioDevice,
  AudioSelection,
  Sound,
} from "@/lib/desktop/recording"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Slider } from "@/ui/components/slider"
import { Switch } from "@/ui/components/switch"
import { PlayIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { sliderValue } from "@/ui/lib/utils"

import { ChoiceSelect, ChoiceSetting } from "../choice-setting"
import { SettingsSubsection } from "../settings-panel"
import type { RecorderForm } from "./desktop-settings"

function Volume(props: {
  label: string
  value: AudioSelection
  onChange: (patch: Partial<AudioSelection>) => void
  limited?: boolean
}) {
  return (
    <div class="flex items-center gap-3">
      <Show when={props.value.enabled}>
        <div class="w-24">
          <Slider
            class="[&_[data-slot=slider-track]]:bg-foreground/15"
            min={0}
            max={100}
            step={1}
            value={[props.value.volume]}
            aria-label={t("{name} volume", { name: props.label })}
            onValueChange={(next) =>
              props.onChange({ volume: sliderValue(next) })
            }
          />
        </div>
        <span class="text-foreground-dim w-9 text-right text-xs tabular-nums">
          {props.value.volume}%
        </span>
      </Show>
      <Switch
        checked={props.value.enabled}
        disabled={props.limited && !props.value.enabled}
        onCheckedChange={(enabled) => props.onChange({ enabled })}
      />
    </div>
  )
}

const deviceKey = (device: AudioDevice) => device.kind + ":" + device.id

// Retain disconnected devices and apps so users can disable them. New
// devices stay off until the user opts in, including microphones.
export function AudioSettings(props: RecorderForm) {
  return (
    <>
      <AudioSources {...props} />
      <Show when={typeof props.recording.listNotificationSounds === "function"}>
        <NotificationSettings {...props} />
      </Show>
    </>
  )
}

function AudioSources(props: RecorderForm) {
  const byApp = () => props.settings.audioMode === "applications"
  const devices = createMemo(() => {
    const sources = new Map(
      (props.status?.availableAudioDevices ?? []).map((device) => [
        deviceKey(device),
        { ...device, enabled: false, volume: 100 },
      ]),
    )
    for (const device of props.settings.audioDevices)
      sources.set(deviceKey(device), device)
    return [...sources.values()].filter(
      (device) => device.kind === "input" || !byApp(),
    )
  })
  const applications = createMemo(() => {
    if (!byApp()) return []
    const sources = new Map(
      props.status?.availableAudioApplications?.map((app) => [app.id, app]),
    )
    for (const app of props.settings.audioApplications) {
      sources.set(app.id, {
        ...(sources.get(app.id) ?? app),
        enabled: app.enabled,
        volume: app.volume,
      })
    }
    return [...sources.values()]
  })
  // OBS uses one of its 64 channels for video.
  const limited = () =>
    devices().filter((d) => d.enabled).length +
      applications().filter((a) => a.enabled && a.window).length >=
    63
  return (
    <SettingsSubsection id="audio" title={t("Audio sources")}>
      <SettingRows>
        <ChoiceSetting
          compact
          id="capture-audio"
          title={t("Capture audio from")}
          value={props.settings.audioMode}
          options={["devices", "applications"] as const}
          getOptionLabel={(mode) =>
            mode === "devices" ? t("Devices") : t("Applications")
          }
          onChange={(audioMode) => props.edit({ audioMode })}
        />
        <For each={devices()} keyed={deviceKey}>
          {(device) => (
            <SettingRow
              class="py-2.5 break-words"
              title={device().label}
              description={device().kind === "input" ? t("Input") : t("Output")}
            >
              <Volume
                label={device().label}
                value={device()}
                limited={limited()}
                onChange={(patch) =>
                  props.edit({
                    audioDevices: [
                      ...props.settings.audioDevices.filter(
                        (d) => deviceKey(d) !== deviceKey(device()),
                      ),
                      { ...device(), ...patch },
                    ],
                  })
                }
              />
            </SettingRow>
          )}
        </For>
        <For each={applications()} keyed={(app) => app.id}>
          {(app) => (
            <SettingRow
              class="py-2.5 break-words"
              title={app().name}
              description={app().window}
            >
              <Volume
                label={app().name}
                value={app()}
                limited={limited()}
                onChange={(patch) =>
                  props.edit({
                    audioApplications: [
                      ...props.settings.audioApplications.filter(
                        (a) => a.id !== app().id,
                      ),
                      { ...app(), ...patch },
                    ],
                  })
                }
              />
            </SettingRow>
          )}
        </For>
        <Show when={devices().length + applications().length === 0}>
          <p class="text-foreground-dim text-sm">
            {t("No audio sources available.")}
          </p>
        </Show>
      </SettingRows>
    </SettingsSubsection>
  )
}

function NotificationSettings(props: RecorderForm) {
  const [sounds, setSounds] = createSignal<{ path: string; name: string }[]>([])
  onSettled(() => {
    void props.recording
      .listNotificationSounds()
      .then(setSounds)
      .catch(() => undefined)
  })
  const label = (path: string) =>
    path
      ? (sounds().find((s) => s.path === path)?.name ??
        path.split(/[\\/]/).at(-1) ??
        path)
      : t("Default")
  const titles = {
    replayBufferStarted: t("Replay buffer started"),
    clipSaved: t("Clip saved"),
  }
  const events: Sound[] = ["replayBufferStarted", "clipSaved"]
  return (
    <SettingsSubsection
      id="sounds"
      title={t("Notification sounds")}
      action={
        <Show
          when={
            typeof props.recording.openNotificationSoundsFolder === "function"
          }
        >
          <Button
            type="button"
            variant="secondary"
            onClick={() =>
              props.recording
                .openNotificationSoundsFolder()
                .catch((cause) => toast.error(errorMessage(cause)))
            }
          >
            {t("Open sounds folder")}
          </Button>
        </Show>
      }
    >
      <SettingRows>
        <For each={events}>
          {(event) => {
            const sound = () => props.settings.notificationSounds[event]
            const change = (patch: Partial<ReturnType<typeof sound>>) =>
              props.edit({
                notificationSounds: {
                  ...props.settings.notificationSounds,
                  [event]: { ...sound(), ...patch },
                },
              })
            return (
              <SettingRow class="py-2.5" title={titles[event]} stack>
                <div class="flex flex-wrap items-center justify-end gap-3">
                  <Show
                    when={
                      sound().enabled && (sounds().length > 0 || sound().path)
                    }
                  >
                    <ChoiceSelect
                      id={"sound-" + event}
                      class="mr-auto w-36"
                      aria-label={titles[event] + " · " + t("Sound file")}
                      value={sound().path}
                      options={["", ...sounds().map((option) => option.path)]}
                      getOptionLabel={label}
                      onChange={(path) => change({ path })}
                    />
                  </Show>
                  <Show
                    when={
                      typeof props.recording.previewNotificationSound ===
                      "function"
                    }
                  >
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      aria-label={t("Preview {name}", {
                        name: titles[event],
                      })}
                      disabled={!sound().enabled}
                      onClick={() =>
                        props.recording
                          .previewNotificationSound(event)
                          .catch((cause) => toast.error(errorMessage(cause)))
                      }
                    >
                      <PlayIcon />
                    </Button>
                  </Show>
                  <Volume
                    label={titles[event]}
                    value={sound()}
                    onChange={change}
                  />
                </div>
              </SettingRow>
            )
          }}
        </For>
      </SettingRows>
    </SettingsSubsection>
  )
}
