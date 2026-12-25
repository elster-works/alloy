import { revalidate } from "@solidjs/router"
import { For, Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig, LimitsConfig, UploadLimits } from "@/api/schema.gen"
import { message, t } from "@/i18n"
import {
  UPLOAD_MAX_BYTES,
  UPLOAD_MAX_PIXELS,
  UPLOAD_TTL_MAX_SEC,
  UPLOAD_TTL_MIN_SEC,
} from "@/lib/contracts"
import { fieldValues } from "@/lib/field-values"
import { getInstanceInfo } from "@/lib/instance-queries"
import { invalidateStorageUsage } from "@/lib/user-queries"
import { Callout } from "@/ui/components/callout"
import { Input } from "@/ui/components/input"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { CircleAlertIcon } from "@/ui/icons"

import { createAdminForm } from "./admin-config-context"
import { SettingsSections, SettingsSubsection } from "./settings-panel"

const MIB = 1024 * 1024
const GIB = 1024 * MIB

const SCREENSHOTS = ["screenshotMaxBytes", "screenshotMaxPixels"] as const
const ARTWORK = [
  "avatarMaxBytes",
  "bannerMaxBytes",
  "gameAssetMaxBytes",
] as const
const FIELDS = [...SCREENSHOTS, ...ARTWORK]

type UploadField = keyof UploadLimits

function sizeField(label: string, hint?: string) {
  return { label, hint, scale: MIB, max: UPLOAD_MAX_BYTES }
}

const FIELD_INFO = {
  screenshotMaxBytes: sizeField(message("Screenshot size (MiB)")),
  screenshotMaxPixels: {
    label: message("Screenshot resolution (megapixels)"),
    hint: message("Maximum width × height, including rotated edits."),
    scale: 1_000_000,
    max: UPLOAD_MAX_PIXELS,
  },
  avatarMaxBytes: sizeField(
    message("Avatar size (MiB)"),
    message("Includes avatars synced from sign-in providers."),
  ),
  bannerMaxBytes: sizeField(message("Profile banner size (MiB)")),
  gameAssetMaxBytes: sizeField(message("Game artwork size (MiB)")),
}

function fieldValue(
  draft: Record<UploadField, string>,
  key: UploadField,
): number {
  return Math.round(Number(draft[key]) * FIELD_INFO[key].scale)
}

function validField(value: number, max: number): boolean {
  return Number.isSafeInteger(value) && value > 0 && value <= max
}

export function UploadLimitsSettingsContent(props: { config: AdminConfig }) {
  const saved = () => props.config.uploadLimits
  const { values, setValue, saving, valid } = createAdminForm({
    draft: (config) =>
      fieldValues(FIELDS, (key) =>
        String(config.uploadLimits[key] / FIELD_INFO[key].scale),
      ),
    dirty: (value) =>
      FIELDS.some((key) => fieldValue(value, key) !== saved()[key]),
    validate: (value) =>
      FIELDS.every((key) =>
        validField(fieldValue(value, key), FIELD_INFO[key].max),
      )
        ? null
        : t("Fix the invalid settings before saving."),
    save: (value) =>
      api.replaceAdminUploadLimits({
        body: fieldValues(FIELDS, (key) => fieldValue(value, key)),
      }),
    // Upload screens read the effective limits from the instance info.
    afterSave: () => revalidate(getInstanceInfo.key),
  })

  function renderFields(fields: readonly UploadField[]) {
    return (
      <SettingRows>
        <For each={fields}>
          {(key) => {
            const field = FIELD_INFO[key]
            const invalid = () =>
              !validField(fieldValue(values(), key), field.max)
            return (
              <SettingRow
                title={t(field.label)}
                description={field.hint ? t(field.hint) : undefined}
                htmlFor={key}
              >
                <Input
                  id={key}
                  type="number"
                  inputmode="decimal"
                  min={1 / field.scale}
                  max={field.max / field.scale}
                  step="any"
                  value={values()[key]}
                  disabled={saving()}
                  aria-invalid={invalid() ? "true" : undefined}
                  class="w-24 text-right tabular-nums sm:w-36"
                  onInput={(event) => setValue(key, event.currentTarget.value)}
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
        description={t(
          "Applies to new uploads, edits, and queued screenshots.",
        )}
      >
        {renderFields(SCREENSHOTS)}
      </SettingsSubsection>
      <SettingsSubsection
        id="other-images"
        title={t("Profile images & artwork")}
        description={t("Limits apply before resizing (24 MP decode cap).")}
      >
        {renderFields(ARTWORK)}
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

function validQuota(quota: number | null): boolean {
  return quota === null || validField(quota, Number.MAX_SAFE_INTEGER)
}

function validTtl(ttl: number): boolean {
  return (
    Number.isSafeInteger(ttl) &&
    ttl >= UPLOAD_TTL_MIN_SEC &&
    ttl <= UPLOAD_TTL_MAX_SEC
  )
}

function validStorageLimits(limits: LimitsConfig): boolean {
  return (
    validQuota(limits.defaultStorageQuotaBytes) && validTtl(limits.uploadTtlSec)
  )
}

function StorageLimitsSettings(props: { config: AdminConfig }) {
  const saved = () => props.config.limits
  const { values, setValue, saving, valid } = createAdminForm({
    draft: (config) => storageDraft(config.limits),
    dirty: (value) => {
      const next = limitsFromStorageDraft(value)
      return (
        next.defaultStorageQuotaBytes !== saved().defaultStorageQuotaBytes ||
        next.uploadTtlSec !== saved().uploadTtlSec
      )
    },
    validate: (value) =>
      validStorageLimits(limitsFromStorageDraft(value))
        ? null
        : t("Fix the invalid settings before saving."),
    save: (value) =>
      api.replaceAdminLimits({ body: limitsFromStorageDraft(value) }),
    afterSave: () => invalidateStorageUsage(),
  })
  const next = () => limitsFromStorageDraft(values())
  const quotaChanged = () =>
    next().defaultStorageQuotaBytes !== saved().defaultStorageQuotaBytes

  return (
    <SettingsSubsection
      id="storage-limits"
      title={t("Storage & uploads")}
      description={t(
        "Fallback storage quota and lifetime for future upload links.",
      )}
    >
      <SettingRows>
        <SettingRow
          title={t("Default storage quota (GiB)")}
          description={t(
            "Fallback quota when neither a user override nor their groups set one. Leave empty for unlimited.",
          )}
          htmlFor="default-storage-quota"
        >
          <Input
            id="default-storage-quota"
            type="number"
            inputmode="decimal"
            min={0}
            step="any"
            value={values().quotaGib}
            placeholder={t("Unlimited")}
            disabled={saving()}
            aria-invalid={
              validQuota(next().defaultStorageQuotaBytes) ? undefined : "true"
            }
            class="w-24 text-right tabular-nums sm:w-36"
            onInput={(event) => setValue("quotaGib", event.currentTarget.value)}
          />
        </SettingRow>
        <SettingRow
          title={t("Upload link lifetime (minutes)")}
          description={t("Time before a clip upload link expires.")}
          htmlFor="upload-ttl"
        >
          <Input
            id="upload-ttl"
            type="number"
            inputmode="decimal"
            min={UPLOAD_TTL_MIN_SEC / 60}
            max={UPLOAD_TTL_MAX_SEC / 60}
            step="any"
            value={values().uploadTtlMinutes}
            disabled={saving()}
            aria-invalid={validTtl(next().uploadTtlSec) ? undefined : "true"}
            class="w-24 text-right tabular-nums sm:w-36"
            onInput={(event) =>
              setValue("uploadTtlMinutes", event.currentTarget.value)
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
      <Show when={valid() && quotaChanged()}>
        <Callout tone="warning" class="mt-3">
          <CircleAlertIcon />
          <span>
            {t(
              "Saving applies the new default at once to every account without its own or a group quota. Accounts over it can't start uploads, and their uploads in progress can fail.",
            )}
          </span>
        </Callout>
      </Show>
    </SettingsSubsection>
  )
}
