import { query } from "@solidjs/router"
import { createMemo, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  RenditionTierConfig,
  TranscodingCapabilities,
} from "@/api/schema.gen"
import { createAdminForm } from "@/components/routes/settings/admin-config-context"
import { TranscodingLadder } from "@/components/routes/settings/admin-transcoding-ladder"
import {
  encoderUnavailable,
  ffmpegBadgeLabel,
  findProbe,
  formFromConfig,
  formsEqual,
  sortTiers,
  type LadderTier,
  validateForm,
  AUDIO_BITRATES,
  HARDWARE_ACCELERATION_LABELS,
  HARDWARE_ACCELERATIONS,
  TRANSCODE_VIDEO_CODECS,
  VIDEO_CODEC_LABELS,
} from "@/components/routes/settings/admin-transcoding-validation"
import {
  ChoiceRow,
  SettingsSections,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import {
  type ServiceBadge,
  SettingsServiceStatus,
  useServiceStatus,
} from "@/components/routes/settings/settings-service-status"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { Callout } from "@/ui/components/callout"
import { Input } from "@/ui/components/input"
import { Section, SectionContent } from "@/ui/components/section"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { TriangleAlertIcon } from "@/ui/icons"

/** The cached ffmpeg probe (`getAdminTranscodingCapabilities`). */
const getTranscodingCapabilities = query(
  () => api.getAdminTranscodingCapabilities(),
  "adminTranscodingCapabilities",
)

export function TranscodingSettingsContent(props: { config: AdminConfig }) {
  const saved = () => props.config.transcoding
  const probe = useServiceStatus(getTranscodingCapabilities)
  const capabilities = probe.status

  // Keep the last working probe on a failed manual refresh.
  async function reDetect() {
    const next = await api.getAdminTranscodingCapabilities({
      query: { refresh: "true" },
    })
    query.set(getTranscodingCapabilities.keyFor(), next)
    probe.accept(next)
  }

  const { values, setValue } = createAdminForm({
    draft: (config) => formFromConfig(config.transcoding),
    dirty: (value) => !formsEqual(value, saved()),
    validate: (value) => {
      const result = validateForm(value, capabilities())
      return result.valid
        ? null
        : (result.message ?? t("Fix the invalid settings before saving."))
    },
    save: (value) =>
      api.updateAdminTranscodingConfig({
        body: {
          videoCodec: value.videoCodec,
          hardwareAcceleration: value.hardwareAcceleration,
          vaapiDevice: value.vaapiDevice.trim(),
          quality: value.quality,
          audioBitrateKbps: value.audioBitrateKbps,
          // Rows stay put while being edited; they settle into order on save.
          tiers: sortTiers(value.tiers).map((tier) => {
            const config: RenditionTierConfig = {
              height: tier.height,
              maxFps: tier.maxFps,
              maxrateKbps: tier.maxrateKbps,
            }
            if (tier.codec) config.codec = tier.codec
            if (tier.og) config.og = true
            return config
          }),
        },
      }),
  })

  const validation = createMemo(() => validateForm(values(), capabilities()))
  const selectedProbe = () => {
    const caps = capabilities()
    return values().hardwareAcceleration === "none" || !caps
      ? null
      : findProbe(caps, values().videoCodec, values().hardwareAcceleration)
  }

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <SettingsSubsection
            id="codec"
            title={t("Codec & encoding")}
            action={
              <SettingsServiceStatus
                badge={transcodingBadge(capabilities())}
                error={probe.error()}
                refreshLabel={t("Re-detect")}
                refreshPendingLabel={t("Detecting...")}
                refreshSuccessLabel={t("Detected")}
                failureLabel={t("Couldn't detect encoders")}
                onRefresh={reDetect}
              />
            }
          >
            <Show when={probe.error() && !capabilities()}>
              <Callout tone="destructive" class="text-xs">
                <TriangleAlertIcon />
                <span>
                  {errorMessage(probe.error(), t("Couldn't detect encoders"))}
                </span>
              </Callout>
            </Show>
            <SettingRows>
              <ChoiceRow
                title={t("Video codec")}
                hint={t(
                  "Default for all renditions; individual tiers can override it.",
                )}
                id="transcoding-codec"
                value={values().videoCodec}
                options={TRANSCODE_VIDEO_CODECS}
                getOptionLabel={(codec) => VIDEO_CODEC_LABELS[codec]}
                onChange={(videoCodec) => setValue("videoCodec", videoCodec)}
              />

              <ChoiceRow
                title={t("Hardware acceleration")}
                hint={t("Decoding and scaling always run on the CPU.")}
                id="transcoding-hwaccel"
                triggerClass="w-full @lg:w-56"
                value={values().hardwareAcceleration}
                options={HARDWARE_ACCELERATIONS}
                getOptionLabel={(accel) => HARDWARE_ACCELERATION_LABELS[accel]}
                unavailable={(accel) =>
                  encoderUnavailable(capabilities(), values().videoCodec, accel)
                }
                onChange={(accel) => setValue("hardwareAcceleration", accel)}
                footer={<HardwareAccelerationNote probe={selectedProbe()} />}
              />

              <Show when={values().hardwareAcceleration === "vaapi"}>
                <SettingRow
                  title={t("VA-API device")}
                  htmlFor="transcoding-vaapi-device"
                  align={validation().vaapiDeviceMessage ? "start" : "center"}
                  stack
                >
                  <div class="flex w-full flex-col gap-1.5 @lg:w-56">
                    <Input
                      id="transcoding-vaapi-device"
                      value={values().vaapiDevice}
                      onInput={(event) =>
                        setValue("vaapiDevice", event.currentTarget.value)
                      }
                      placeholder="/dev/dri/renderD128"
                      aria-invalid={
                        validation().vaapiDeviceMessage ? "true" : undefined
                      }
                    />
                    <Show when={validation().vaapiDeviceMessage}>
                      {(message) => (
                        <p class="text-destructive text-2xs">{message()}</p>
                      )}
                    </Show>
                  </div>
                </SettingRow>
              </Show>
            </SettingRows>
          </SettingsSubsection>

          <SettingsSubsection id="audio" title={t("Audio")}>
            <SettingRows>
              <ChoiceRow
                title={t("Audio bitrate")}
                hint={t("Stereo AAC bitrate for all renditions.")}
                id="transcoding-audio"
                value={values().audioBitrateKbps}
                options={AUDIO_BITRATES}
                getOptionLabel={(kbps) => t("{kbps} kbps", { kbps })}
                onChange={(audioBitrateKbps) =>
                  setValue("audioBitrateKbps", audioBitrateKbps)
                }
              />
            </SettingRows>
          </SettingsSubsection>

          <TranscodingLadder
            values={values()}
            validation={validation()}
            setTiers={(update) => setTiers(values().tiers, update)}
          />

          <p class="text-foreground-dim text-xs">
            {t("Existing clips re-encode in the background.")}
          </p>
        </SettingsSections>
      </SectionContent>
    </Section>
  )

  function setTiers(
    current: readonly LadderTier[],
    update: (tiers: LadderTier[]) => LadderTier[],
  ) {
    // Plain copies, so the update builds the next list from values rather
    // than from the store's live rows.
    setValue("tiers", update(current.map((tier) => ({ ...tier }))))
  }
}

function transcodingBadge(
  capabilities: TranscodingCapabilities | null,
): ServiceBadge | null {
  if (!capabilities) return null
  if (!capabilities.version)
    return { label: t("ffmpeg not detected"), variant: "danger" }
  return {
    label: ffmpegBadgeLabel(capabilities),
    variant: capabilities.jellyfin ? "accent" : "default",
    tooltip: capabilities.version,
  }
}

function HardwareAccelerationNote(props: {
  probe: ReturnType<typeof findProbe> | null
}) {
  return (
    <Show
      when={props.probe && props.probe.status !== "ok" ? props.probe : null}
    >
      {(probe) => {
        const labels = () => ({
          backend: HARDWARE_ACCELERATION_LABELS[probe().acceleration],
          codec: VIDEO_CODEC_LABELS[probe().codec],
        })
        return (
          <Callout tone="destructive" class="text-xs">
            <TriangleAlertIcon />
            {probe().status === "missing"
              ? t(
                  "This ffmpeg build has no {backend} encoder for {codec}. Pick another backend or install jellyfin-ffmpeg.",
                  labels(),
                )
              : t(
                  "The {backend} encoder for {codec} failed its test on this server. Pick another backend or check the GPU drivers.",
                  labels(),
                )}
            <Show when={probe().error}>
              {(error) => (
                <span class="text-foreground-muted text-2xs mt-1 block font-mono break-words">
                  {error()}
                </span>
              )}
            </Show>
          </Callout>
        )
      }}
    </Show>
  )
}
