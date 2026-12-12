import { For, Show } from "solid-js"

import { t } from "@/i18n"
import {
  BITRATES,
  FRAME_RATES,
  PRESETS,
  RESOLUTIONS,
  type RecordingSettings,
} from "@/lib/desktop/recording"
import { formatMediaDurationMs } from "@/lib/media-time"
import { Field, FieldLabel } from "@/ui/components/field"
import { Slider } from "@/ui/components/slider"
import { CheckIcon } from "@/ui/icons"
import { sliderValue } from "@/ui/lib/utils"

import { ChoiceSelect, type ChoiceProps } from "../choice-setting"
import { SettingsSubsection } from "../settings-panel"
import type { RecorderForm } from "./desktop-settings"

function ChoiceField<T extends string | number>(
  props: ChoiceProps<T> & { title: string },
) {
  return (
    <Field class="min-w-0">
      <FieldLabel for={props.id}>{props.title}</FieldLabel>
      <ChoiceSelect {...props} class="w-full" />
    </Field>
  )
}

const codecs = { h264: "H.264", hevc: "HEVC", av1: "AV1" }

export function QualitySettings(props: RecorderForm) {
  const profiles = {
    low: t("Low"),
    standard: t("Standard"),
    high: t("High"),
    custom: t("Custom"),
  }
  const quality = (profile: RecordingSettings["qualityProfile"]) =>
    profile === "custom" ? props.settings.customQuality : PRESETS[profile]
  const customize = (values: Partial<RecordingSettings["customQuality"]>) => {
    const { resolution, fps, bitrate } = props.settings
    const customQuality = { resolution, fps, bitrate, ...values }
    props.edit({ ...customQuality, qualityProfile: "custom", customQuality })
  }
  const gpuOptions = () => [
    ...new Set([
      "auto",
      ...(props.status?.availableGpus ?? []),
      props.settings.gpu,
    ]),
  ]
  const codecOptions = () =>
    props.settings.encoder === "software"
      ? (["h264"] as const)
      : (props.status?.availableCodecs ?? [])
  return (
    <>
      <SettingsSubsection id="presets" title={t("Quality preset")}>
        <div
          class="grid grid-cols-2 gap-2 @[26rem]:grid-cols-4"
          role="radiogroup"
          aria-label={t("Quality preset")}
        >
          <For each={["low", "standard", "high", "custom"] as const}>
            {(profile) => (
              <label class="min-w-0 cursor-pointer">
                <input
                  type="radio"
                  class="peer sr-only"
                  name="quality-profile"
                  aria-label={profiles[profile]}
                  checked={props.settings.qualityProfile === profile}
                  onChange={() =>
                    props.edit({ ...quality(profile), qualityProfile: profile })
                  }
                />
                <span class="border-border hover:bg-foreground/5 peer-checked:border-accent peer-checked:bg-accent-soft peer-focus-visible:ring-accent flex h-full flex-col gap-1 rounded-xl border px-1.5 py-2 transition-colors peer-focus-visible:ring-2 peer-focus-visible:ring-offset-2 @lg:p-3">
                  <span class="flex items-center justify-between gap-1 text-sm font-semibold">
                    {profiles[profile]}
                    <Show when={props.settings.qualityProfile === profile}>
                      <CheckIcon class="text-accent size-4 shrink-0" />
                    </Show>
                  </span>
                  <span class="text-foreground-muted text-2xs tabular-nums @lg:text-xs">
                    {quality(profile).resolution === "source"
                      ? t("Source")
                      : quality(profile).resolution}{" "}
                    · {quality(profile).fps} FPS
                  </span>
                  <span class="text-foreground-dim text-2xs tabular-nums @lg:text-xs">
                    {quality(profile).bitrate === "auto"
                      ? t("Automatic")
                      : quality(profile).bitrate + " Mbps"}
                  </span>
                </span>
              </label>
            )}
          </For>
        </div>
      </SettingsSubsection>
      <SettingsSubsection id="encoding" title={t("Video encoding")}>
        <div class="grid grid-cols-2 gap-x-3 gap-y-4 @sm:grid-cols-3">
          <ChoiceField
            id="capture-resolution"
            title={t("Resolution")}
            value={props.settings.resolution}
            options={RESOLUTIONS}
            getOptionLabel={(value) =>
              value === "source" ? t("Source") : value
            }
            onChange={(resolution) => customize({ resolution })}
          />
          <ChoiceField
            id="capture-fps"
            title={t("Frame rate")}
            value={props.settings.fps}
            options={FRAME_RATES}
            getOptionLabel={(fps) => fps + " FPS"}
            onChange={(fps) => customize({ fps })}
          />
          <ChoiceField
            id="capture-bitrate"
            title={t("Bitrate")}
            value={props.settings.bitrate}
            options={BITRATES}
            getOptionLabel={(value) =>
              value === "auto" ? t("Automatic") : value + " Mbps"
            }
            onChange={(bitrate) => customize({ bitrate })}
          />
          <ChoiceField
            id="capture-encoder"
            title={t("Video encoder")}
            value={props.settings.encoder}
            options={["hardware", "software"] as const}
            getOptionLabel={(encoder) =>
              encoder === "hardware" ? "GPU" : "CPU"
            }
            onChange={(encoder) =>
              props.edit({
                encoder,
                codec: encoder === "software" ? "h264" : props.settings.codec,
              })
            }
          />
          <ChoiceField
            id="capture-codec"
            title={t("Codec")}
            value={props.settings.codec}
            options={codecOptions()}
            disabled={
              codecOptions().length === 0 ||
              props.settings.encoder === "software"
            }
            getOptionLabel={(codec) => codecs[codec]}
            onChange={(codec) => props.edit({ codec })}
          />
          <ChoiceField
            id="capture-gpu"
            title="GPU"
            value={props.settings.gpu}
            options={gpuOptions()}
            disabled={
              props.settings.encoder === "software" || gpuOptions().length < 2
            }
            getOptionLabel={(gpu) =>
              gpu === "auto" ? t("Automatic") : gpu.replace(/^adapter:\d+:/, "")
            }
            onChange={(gpu) => props.edit({ gpu })}
          />
        </div>
      </SettingsSubsection>
      <SettingsSubsection id="replay" title={t("Replay buffer")}>
        <div class="grid gap-4 @sm:grid-cols-[minmax(0,1fr)_10rem] @lg:grid-cols-3">
          <div class="flex flex-col gap-2 @lg:col-span-2">
            <div class="flex items-center justify-between text-sm font-medium">
              <span>{t("Replay length")}</span>
              <span class="text-accent tabular-nums">
                {formatMediaDurationMs(
                  props.settings.replayBufferSeconds * 1000,
                )}
              </span>
            </div>
            <Slider
              class="[&_[data-slot=slider-track]]:bg-foreground/15"
              aria-label={t("Replay length")}
              size="touch"
              min={15}
              max={600}
              step={15}
              value={[props.settings.replayBufferSeconds]}
              onValueChange={(next) =>
                props.edit({ replayBufferSeconds: sliderValue(next) })
              }
            />
          </div>
          <ChoiceField
            id="buffer-storage"
            title={t("Buffer storage")}
            value={props.settings.bufferStorage}
            options={["memory", "disk"] as const}
            getOptionLabel={(type) =>
              type === "memory" ? t("Memory") : t("Disk")
            }
            onChange={(bufferStorage) => props.edit({ bufferStorage })}
          />
        </div>
      </SettingsSubsection>
    </>
  )
}
