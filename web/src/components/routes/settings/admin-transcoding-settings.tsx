import { query } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, For, onSettled, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  RenditionTierConfig,
  TranscodingCapabilities,
  UpdateAdminTranscodingConfigRequest,
} from "@/api/schema.gen"
import {
  createSavedForm,
  useAdminConfigMutation,
} from "@/components/routes/settings/admin-config-context"
import { TranscodingLadder } from "@/components/routes/settings/admin-transcoding-ladder"
import {
  ffmpegBadgeLabel,
  findProbe,
  formFromConfig,
  formsEqual,
  sortTiers,
  type LadderTier,
  type TranscodingForm,
  validateForm,
  AUDIO_BITRATES,
  HARDWARE_ACCELERATION_LABELS,
  HARDWARE_ACCELERATIONS,
  TRANSCODE_VIDEO_CODECS,
  VIDEO_CODEC_LABELS,
} from "@/components/routes/settings/admin-transcoding-validation"
import {
  SettingsSections,
  SettingsServiceStatus,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import { useSettingsSaveBar } from "@/components/routes/settings/settings-save-context"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import {
  useActionFeedback,
  type ActionFeedback,
} from "@/lib/use-action-feedback"
import { Callout } from "@/ui/components/callout"
import { Input } from "@/ui/components/input"
import { Section, SectionContent } from "@/ui/components/section"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Spinner } from "@/ui/components/spinner"
import { TriangleAlertIcon } from "@/ui/icons"

/** The cached ffmpeg probe (`getAdminTranscodingCapabilities`). */
const getTranscodingCapabilities = query(
  () => api.getAdminTranscodingCapabilities(),
  "adminTranscodingCapabilities",
)

/**
 * The encoder probe, outside the card's loading boundary: it can take
 * minutes, and the settings stay editable meanwhile (validation treats an
 * unknown probe as "anything goes", as the server does not check it).
 */
function useTranscodingCapabilities() {
  const [capabilities, setCapabilities] =
    createSignal<TranscodingCapabilities | null>(null)
  const [loading, setLoading] = createSignal(true)
  const [error, setError] = createSignal<unknown>(null)

  onSettled(() => {
    let active = true
    void (async () => {
      try {
        const next = await getTranscodingCapabilities()
        if (active) setCapabilities(next)
      } catch (cause) {
        if (active) setError(() => cause)
      } finally {
        if (active) setLoading(false)
      }
    })()
    return () => {
      active = false
    }
  })

  async function reDetect() {
    const next = await api.getAdminTranscodingCapabilities({
      query: { refresh: "true" },
    })
    query.set(getTranscodingCapabilities.keyFor(), next)
    setCapabilities(next)
    setError(null)
  }

  return { capabilities, loading, error, reDetect }
}

export function TranscodingSettingsContent(props: { config: AdminConfig }) {
  const saved = () => props.config.transcoding
  const saveTranscoding = useAdminConfigMutation(
    (body: UpdateAdminTranscodingConfigRequest) =>
      api.updateAdminTranscodingConfig({ body }),
  )
  const saving = saveTranscoding.isPending
  const detectionFeedback = useActionFeedback()
  const probe = useTranscodingCapabilities()
  const capabilities = probe.capabilities

  // The saved config is the source of truth: the form adopts a new one while
  // untouched, and a save resets it to what the server normalized/clamped.
  const { form, saveForm } = createSavedForm<TranscodingForm>(
    () => formFromConfig(saved()),
    {
      onSubmit: async (value, current) => {
        const result = validateForm(value, capabilities())
        if (!result.valid) {
          throw new Error(
            result.message ?? t("Fix the invalid settings before saving."),
          )
        }
        const updated = await saveTranscoding.mutateAsync({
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
        })
        current.reset(formFromConfig(updated.transcoding))
      },
    },
  )
  const values = () => form().values

  const validation = createMemo(() => validateForm(values(), capabilities()))
  const dirty = createMemo(() => !formsEqual(values(), saved()))
  const selectedProbe = () => {
    const caps = capabilities()
    return values().hardwareAcceleration === "none" || !caps
      ? null
      : findProbe(caps, values().videoCodec, values().hardwareAcceleration)
  }

  useSettingsSaveBar(saveForm, {
    dirty,
    saving,
    valid: () => validation().valid,
  })

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <SettingsSubsection
            id="codec"
            title={t("Codec & encoding")}
            action={
              <TranscodingStatusHeader
                capabilities={capabilities()}
                loading={probe.loading()}
                error={probe.error()}
                feedback={detectionFeedback.feedback()}
                onReDetect={() =>
                  void detectionFeedback.run(
                    probe.reDetect,
                    t("Couldn't detect encoders"),
                  )
                }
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
              <TranscodingChoiceSetting
                title={t("Video codec")}
                hint={t(
                  "Default for all renditions; individual tiers can override it.",
                )}
                id="transcoding-codec"
                value={values().videoCodec}
                options={TRANSCODE_VIDEO_CODECS}
                getOptionLabel={(codec) => VIDEO_CODEC_LABELS[codec]}
                onChange={(videoCodec) =>
                  form().setValue("videoCodec", videoCodec)
                }
              />

              <SettingRow
                title={t("Hardware acceleration")}
                hint={t("Decoding and scaling always run on the CPU.")}
                htmlFor="transcoding-hwaccel"
                stack
                footer={
                  <HardwareAccelerationNote
                    probe={selectedProbe()}
                    form={values()}
                  />
                }
              >
                <Select
                  value={values().hardwareAcceleration}
                  onValueChange={(value) => {
                    const accel = HARDWARE_ACCELERATIONS.find(
                      (option) => option === value,
                    )
                    if (accel) form().setValue("hardwareAcceleration", accel)
                  }}
                >
                  <SelectTrigger
                    id="transcoding-hwaccel"
                    size="sm"
                    class="w-full @lg:w-56"
                  >
                    <SelectValue>
                      {
                        HARDWARE_ACCELERATION_LABELS[
                          values().hardwareAcceleration
                        ]
                      }
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent align="end">
                    <For each={HARDWARE_ACCELERATIONS}>
                      {(accel) => {
                        const unavailable = () => {
                          const caps = capabilities()
                          if (accel === "none" || caps === null) return false
                          return (
                            findProbe(caps, values().videoCodec, accel)
                              ?.status !== "ok"
                          )
                        }
                        return (
                          <SelectItem value={accel} disabled={unavailable()}>
                            {HARDWARE_ACCELERATION_LABELS[accel]}
                            {unavailable() ? ` ${t("(unavailable)")}` : ""}
                          </SelectItem>
                        )
                      }}
                    </For>
                  </SelectContent>
                </Select>
              </SettingRow>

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
                        form().setValue(
                          "vaapiDevice",
                          event.currentTarget.value,
                        )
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
              <TranscodingChoiceSetting
                title={t("Audio bitrate")}
                hint={t("Stereo AAC bitrate for all renditions.")}
                id="transcoding-audio"
                value={values().audioBitrateKbps}
                options={AUDIO_BITRATES}
                getOptionLabel={(kbps) => t("{kbps} kbps", { kbps })}
                onChange={(audioBitrateKbps) =>
                  form().setValue("audioBitrateKbps", audioBitrateKbps)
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
    form().setValue("tiers", update(current.map((tier) => ({ ...tier }))))
  }
}

function TranscodingStatusHeader(props: {
  capabilities: TranscodingCapabilities | null
  loading: boolean
  error: unknown
  feedback: ActionFeedback
  onReDetect: () => void
}) {
  const badge = createMemo<{
    label: JSX.Element
    variant: "default" | "accent" | "danger"
    tooltip?: string
  }>(() => {
    if (props.loading) {
      return {
        label: (
          <>
            <Spinner class="size-3" />
            {t("Detecting...")}
          </>
        ),
        variant: "default",
      }
    }
    if (props.error && !props.capabilities) {
      return {
        label: t("Unavailable"),
        variant: "danger",
        tooltip: errorMessage(props.error, t("Couldn't detect encoders")),
      }
    }
    if (props.capabilities?.version) {
      return {
        label: ffmpegBadgeLabel(props.capabilities),
        variant: props.capabilities.jellyfin ? "accent" : "default",
        tooltip: props.capabilities.version,
      }
    }
    return {
      label: t("ffmpeg not detected"),
      variant: "danger",
    }
  })

  return (
    <SettingsServiceStatus
      badge={badge().label}
      badgeVariant={badge().variant}
      badgeTooltip={badge().tooltip}
      refreshLabel={t("Re-detect")}
      refreshState={props.feedback.state}
      refreshPendingLabel={t("Detecting...")}
      refreshSuccessLabel={t("Detected")}
      refreshErrorLabel={detectionErrorLabel(props.feedback)}
      refreshDisabled={props.loading}
      onRefresh={props.onReDetect}
    />
  )
}

function detectionErrorLabel(feedback: ActionFeedback): string {
  return feedback.state === "error" ? feedback.message : t("Try again")
}

function TranscodingChoiceSetting<T extends string | number>(props: {
  title: string
  hint?: string
  id: string
  value: T
  options: readonly T[]
  getOptionLabel: (option: T) => string
  onChange: (value: T) => void
}) {
  return (
    <SettingRow title={props.title} hint={props.hint} htmlFor={props.id} stack>
      <Select
        value={String(props.value)}
        onValueChange={(next) => {
          const option = props.options.find(
            (candidate) => String(candidate) === next,
          )
          if (option !== undefined) props.onChange(option)
        }}
      >
        <SelectTrigger id={props.id} size="sm" class="w-full @lg:w-48">
          <SelectValue>{props.getOptionLabel(props.value)}</SelectValue>
        </SelectTrigger>
        <SelectContent align="end">
          <For each={props.options}>
            {(option) => (
              <SelectItem value={String(option)}>
                {props.getOptionLabel(option)}
              </SelectItem>
            )}
          </For>
        </SelectContent>
      </Select>
    </SettingRow>
  )
}

function HardwareAccelerationNote(props: {
  probe: ReturnType<typeof findProbe> | null
  form: TranscodingForm
}) {
  return (
    <Show
      when={props.probe && props.probe.status !== "ok" ? props.probe : null}
    >
      {(probe) => (
        <Callout tone="destructive" class="text-xs">
          <TriangleAlertIcon />
          {probe().status === "missing"
            ? t(
                "This ffmpeg build has no {backend} encoder for {codec}. Pick another backend or install jellyfin-ffmpeg.",
                {
                  backend:
                    HARDWARE_ACCELERATION_LABELS[
                      props.form.hardwareAcceleration
                    ],
                  codec: VIDEO_CODEC_LABELS[props.form.videoCodec],
                },
              )
            : t(
                "The {backend} encoder for {codec} failed its test on this server. Pick another backend or check the GPU drivers.",
                {
                  backend:
                    HARDWARE_ACCELERATION_LABELS[
                      props.form.hardwareAcceleration
                    ],
                  codec: VIDEO_CODEC_LABELS[props.form.videoCodec],
                },
              )}
          <Show when={probe().error}>
            {(error) => (
              <span class="text-foreground-muted text-2xs mt-1 block font-mono break-words">
                {error()}
              </span>
            )}
          </Show>
        </Callout>
      )}
    </Show>
  )
}
