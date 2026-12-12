import { revalidate } from "@solidjs/router"
import { createMemo, For, Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig, LimitsConfig, UploadLimits } from "@/api/schema.gen"
import { message, t } from "@/i18n"
import {
  UPLOAD_MAX_BYTES,
  UPLOAD_MAX_PIXELS,
  UPLOAD_TTL_MAX_SEC,
  UPLOAD_TTL_MIN_SEC,
} from "@/lib/contracts"
import { getInstanceInfo } from "@/lib/instance-queries"
import { Callout } from "@/ui/components/callout"
import { Input } from "@/ui/components/input"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"

import { createSavedForm, useAdminConfigMutation } from "./admin-config-context"
import { SettingsSections, SettingsSubsection } from "./settings-panel"
import { useSettingsSaveBar } from "./settings-save-context"

const MIB = 1024 * 1024
const GIB = 1024 * MIB
const FIELDS: readonly {
  key: keyof UploadLimits
  label: string
  hint?: string
  scale: number
  max: number
}[] = [
  {
    key: "screenshotMaxBytes",
    label: message("Screenshot size (MiB)"),
    scale: MIB,
    max: UPLOAD_MAX_BYTES,
  },
  {
    key: "screenshotMaxPixels",
    label: message("Screenshot resolution (megapixels)"),
    hint: message("Maximum width × height, including rotated edits."),
    scale: 1_000_000,
    max: UPLOAD_MAX_PIXELS,
  },
  {
    key: "avatarMaxBytes",
    label: message("Avatar size (MiB)"),
    hint: message("Includes avatars synced from sign-in providers."),
    scale: MIB,
    max: UPLOAD_MAX_BYTES,
  },
  {
    key: "bannerMaxBytes",
    label: message("Profile banner size (MiB)"),
    scale: MIB,
    max: UPLOAD_MAX_BYTES,
  },
  {
    key: "gameAssetMaxBytes",
    label: message("Game artwork size (MiB)"),
    scale: MIB,
    max: UPLOAD_MAX_BYTES,
  },
]

type UploadLimitsDraft = { [Key in keyof UploadLimits]: string }

function draftFromLimits(limits: UploadLimits): UploadLimitsDraft {
  return {
    screenshotMaxBytes: String(limits.screenshotMaxBytes / MIB),
    screenshotMaxPixels: String(limits.screenshotMaxPixels / 1_000_000),
    avatarMaxBytes: String(limits.avatarMaxBytes / MIB),
    bannerMaxBytes: String(limits.bannerMaxBytes / MIB),
    gameAssetMaxBytes: String(limits.gameAssetMaxBytes / MIB),
  }
}

function fieldValue(
  draft: UploadLimitsDraft,
  field: (typeof FIELDS)[number],
): number {
  return Math.round(Number(draft[field.key]) * field.scale)
}

function limitsFromDraft(draft: UploadLimitsDraft): UploadLimits {
  return {
    screenshotMaxBytes: fieldValue(draft, FIELDS[0]),
    screenshotMaxPixels: fieldValue(draft, FIELDS[1]),
    avatarMaxBytes: fieldValue(draft, FIELDS[2]),
    bannerMaxBytes: fieldValue(draft, FIELDS[3]),
    gameAssetMaxBytes: fieldValue(draft, FIELDS[4]),
  }
}

function validField(value: number, max: number): boolean {
  return Number.isSafeInteger(value) && value > 0 && value <= max
}

function validUploadLimits(limits: UploadLimits): boolean {
  return FIELDS.every(({ key, max }) => validField(limits[key], max))
}

export function UploadLimitsSettingsContent(props: { config: AdminConfig }) {
  const saved = () => props.config.uploadLimits
  const saveLimits = useAdminConfigMutation((body: UploadLimits) =>
    api.replaceAdminUploadLimits({ body }),
  )
  const saving = saveLimits.isPending
  const { form, saveForm } = createSavedForm<UploadLimitsDraft>(
    () => draftFromLimits(saved()),
    {
      onSubmit: async (value, current) => {
        const limits = limitsFromDraft(value)
        if (!validUploadLimits(limits))
          throw new Error(t("Fix the invalid settings before saving."))
        const updated = await saveLimits.mutateAsync(limits)
        // Upload screens read the effective limits from the instance info.
        revalidate(getInstanceInfo.key)
        current.reset(draftFromLimits(updated.uploadLimits))
      },
    },
  )

  const valid = createMemo(() =>
    validUploadLimits(limitsFromDraft(form().values)),
  )
  const dirty = () =>
    FIELDS.some(
      (field) => fieldValue(form().values, field) !== saved()[field.key],
    )

  useSettingsSaveBar(saveForm, {
    dirty,
    saving,
    valid,
  })

  function renderFields(fields: readonly (typeof FIELDS)[number][]) {
    return (
      <SettingRows>
        <For each={fields}>
          {(field) => {
            const invalid = () =>
              !validField(fieldValue(form().values, field), field.max)
            return (
              <SettingRow
                title={t(field.label)}
                hint={field.hint ? t(field.hint) : undefined}
                htmlFor={field.key}
              >
                <Input
                  id={field.key}
                  type="number"
                  inputmode="decimal"
                  min={1 / field.scale}
                  max={field.max / field.scale}
                  step="any"
                  value={form().values[field.key]}
                  disabled={saving()}
                  aria-invalid={invalid() ? "true" : undefined}
                  class="w-32"
                  onInput={(event) =>
                    form().setValue(field.key, event.currentTarget.value)
                  }
                />
              </SettingRow>
            )
          }}
        </For>
      </SettingRows>
    )
  }

  return (
    <SettingsSections>
      <SettingsSubsection
        id="screenshots"
        title={t("Screenshots")}
        hint={t("Applies to new uploads, edits, and queued screenshots.")}
      >
        {renderFields(FIELDS.slice(0, 2))}
      </SettingsSubsection>
      <SettingsSubsection
        id="other-images"
        title={t("Profile images & artwork")}
        hint={t("Limits apply before resizing (24 MP decode cap).")}
      >
        {renderFields(FIELDS.slice(2))}
      </SettingsSubsection>
      <Show when={!valid()}>
        <Callout tone="destructive">
          {t("Enter positive limits up to {size} MiB or {pixels} megapixels.", {
            size: UPLOAD_MAX_BYTES / MIB,
            pixels: UPLOAD_MAX_PIXELS / 1_000_000,
          })}
        </Callout>
      </Show>
      <StorageLimitsSettings config={props.config} />
    </SettingsSections>
  )
}

type StorageLimitsDraft = { quotaGib: string; uploadTtlMinutes: string }

function storageDraft(limits: LimitsConfig): StorageLimitsDraft {
  return {
    quotaGib:
      limits.defaultStorageQuotaBytes === null
        ? ""
        : String(limits.defaultStorageQuotaBytes / GIB),
    uploadTtlMinutes: String(limits.uploadTtlSec / 60),
  }
}

/** An empty quota means unlimited storage. */
function limitsFromStorageDraft(draft: StorageLimitsDraft): LimitsConfig {
  const quota = draft.quotaGib.trim()
  return {
    defaultStorageQuotaBytes: quota ? Math.round(Number(quota) * GIB) : null,
    uploadTtlSec: Math.round(Number(draft.uploadTtlMinutes) * 60),
  }
}

function validStorageLimits(limits: LimitsConfig): boolean {
  const { defaultStorageQuotaBytes: quota, uploadTtlSec: ttl } = limits
  return (
    (quota === null || validField(quota, Number.MAX_SAFE_INTEGER)) &&
    Number.isSafeInteger(ttl) &&
    ttl >= UPLOAD_TTL_MIN_SEC &&
    ttl <= UPLOAD_TTL_MAX_SEC
  )
}

function StorageLimitsSettings(props: { config: AdminConfig }) {
  const saved = () => props.config.limits
  const saveLimits = useAdminConfigMutation((body: LimitsConfig) =>
    api.replaceAdminLimits({ body }),
  )
  const saving = saveLimits.isPending
  const { form, saveForm } = createSavedForm<StorageLimitsDraft>(
    () => storageDraft(saved()),
    {
      onSubmit: async (value, current) => {
        const limits = limitsFromStorageDraft(value)
        if (!validStorageLimits(limits))
          throw new Error(t("Fix the invalid settings before saving."))
        const updated = await saveLimits.mutateAsync(limits)
        current.reset(storageDraft(updated.limits))
      },
    },
  )
  const next = createMemo(() => limitsFromStorageDraft(form().values))
  const valid = createMemo(() => validStorageLimits(next()))
  const dirty = () =>
    next().defaultStorageQuotaBytes !== saved().defaultStorageQuotaBytes ||
    next().uploadTtlSec !== saved().uploadTtlSec

  useSettingsSaveBar(saveForm, {
    dirty,
    saving,
    valid,
  })

  return (
    <SettingsSubsection
      id="storage-limits"
      title={t("Storage & uploads")}
      hint={t("Applies to new accounts and future upload links.")}
    >
      <SettingRows>
        <SettingRow
          title={t("Default storage quota (GiB)")}
          hint={t(
            "Starting quota for new accounts. Leave empty for unlimited.",
          )}
          htmlFor="default-storage-quota"
        >
          <Input
            id="default-storage-quota"
            type="number"
            inputmode="decimal"
            min={0}
            step="any"
            value={form().values.quotaGib}
            placeholder={t("Unlimited")}
            disabled={saving()}
            class="w-32"
            onInput={(event) =>
              form().setValue("quotaGib", event.currentTarget.value)
            }
          />
        </SettingRow>
        <SettingRow
          title={t("Upload link lifetime (minutes)")}
          hint={t("Time before a clip upload link expires.")}
          htmlFor="upload-ttl"
        >
          <Input
            id="upload-ttl"
            type="number"
            inputmode="decimal"
            min={UPLOAD_TTL_MIN_SEC / 60}
            max={UPLOAD_TTL_MAX_SEC / 60}
            step="any"
            value={form().values.uploadTtlMinutes}
            disabled={saving()}
            aria-invalid={valid() ? undefined : "true"}
            class="w-32"
            onInput={(event) =>
              form().setValue("uploadTtlMinutes", event.currentTarget.value)
            }
          />
        </SettingRow>
      </SettingRows>
      <Show when={!valid()}>
        <Callout tone="destructive" class="mt-3">
          {t(
            "Enter a positive quota, or leave it empty, and an upload link lifetime from {min} to {max} minutes.",
            { min: UPLOAD_TTL_MIN_SEC / 60, max: UPLOAD_TTL_MAX_SEC / 60 },
          )}
        </Callout>
      </Show>
    </SettingsSubsection>
  )
}
