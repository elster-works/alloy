import type { JSX } from "@solidjs/web"
import { createMemo, createUniqueId, For, Show } from "solid-js"

import type { VideoCodec } from "@/api/schema.gen"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { deriveRenditionNames } from "@/lib/contracts"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from "@/ui/components/input-group"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { Switch } from "@/ui/components/switch"
import { PlusIcon, Trash2Icon, TriangleAlertIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  effectiveOgTierIndex,
  firstTierError,
  newTierId,
  nextTierHeight,
  parseNumberInput,
  sortTiers,
  suggestMaxrateKbps,
  TIER_FIELDS,
  TRANSCODE_VIDEO_CODECS,
  VIDEO_CODEC_LABELS,
} from "./admin-transcoding-validation"
import type {
  LadderTier,
  TranscodingForm,
  validateForm,
} from "./admin-transcoding-validation"

// The layout follows the panel's width, not the viewport's: next to the
// settings sidebar, a tablet-sized window leaves the panel narrower than the
// table. All eight columns fit from 52rem up.
const LADDER_TABLE_CLASS =
  "@[52rem]:grid-cols-[6.5rem_5.5rem_5rem_7rem_minmax(10rem,1fr)_3rem_5.5rem_2rem] @[52rem]:items-center"

export function TranscodingLadder(props: {
  values: TranscodingForm
  validation: ReturnType<typeof validateForm>
  setTiers: (update: (tiers: LadderTier[]) => LadderTier[]) => void
}) {
  const tierNames = createMemo(() =>
    deriveRenditionNames(
      props.values.tiers.map((tier) => ({
        height: tier.height,
        fps: tier.maxFps,
        codec: tier.codec ?? props.values.videoCodec,
      })),
    ),
  )
  const ogIndex = createMemo(() => effectiveOgTierIndex(props.values.tiers))
  const ogRadioName = createUniqueId()

  function addTier() {
    props.setTiers((tiers) => {
      if (tiers.length >= 6) return tiers
      const height = nextTierHeight(tiers)
      const tier: LadderTier = {
        id: newTierId(),
        height,
        maxFps: 60,
        maxrateKbps: suggestMaxrateKbps(height),
        codec: null,
        hdr: false,
        og: false,
      }
      return sortTiers([...tiers, tier])
    })
  }

  function updateTier(index: number, patch: Partial<LadderTier>) {
    props.setTiers((tiers) =>
      tiers.map((tier, tierIndex) =>
        tierIndex === index ? { ...tier, ...patch } : tier,
      ),
    )
  }

  function removeTier(index: number) {
    props.setTiers((tiers) =>
      tiers.length <= 1
        ? tiers
        : tiers.filter((_, tierIndex) => tierIndex !== index),
    )
  }

  function setOgTier(index: number) {
    props.setTiers((tiers) =>
      tiers.map((tier, tierIndex) => ({ ...tier, og: tierIndex === index })),
    )
  }

  return (
    <SettingsSubsection
      id="ladder"
      title={t("Rendition ladder")}
      hint={t(
        "Every tier includes SDR. Enable HDR to add a 10-bit version for HDR clips. AV1 tiers use AV1 for HDR. Other tiers use HEVC.",
      )}
      action={
        <Button
          type="button"
          variant="secondary"
          onClick={addTier}
          disabled={props.values.tiers.length >= 6}
        >
          <PlusIcon />
          {t("Add tier")}
        </Button>
      }
    >
      <div class="border-border bg-surface @container overflow-hidden rounded-xl border">
        <LadderHeader />
        <div class="divide-border divide-y">
          <For each={props.values.tiers} keyed={(tier) => tier.id}>
            {(tier, index) => {
              const rowErrors = () => props.validation.rows[index()]
              // Below the table width a tier is a card: its name and row
              // controls on one line, then the fields in the table's order. A
              // phone gives codec and HDR their own line; a wider panel fits
              // them beside the numbers.
              return (
                <div
                  class={cn(
                    "grid grid-cols-[1fr_1fr_1.25fr] gap-3 p-3 @xl:grid-cols-[1fr_1fr_1.25fr_2.5fr_auto]",
                    LADDER_TABLE_CLASS,
                  )}
                >
                  <span class="bg-accent-soft text-accent col-start-1 row-start-1 w-fit self-center rounded px-1.5 py-0.5 font-mono text-xs font-medium">
                    {Number.isFinite(tier().height)
                      ? tierNames()[index()]
                      : "–"}
                  </span>
                  <For each={TIER_FIELDS}>
                    {(field) => (
                      <LadderField
                        field={field}
                        value={tier()[field.key]}
                        error={rowErrors()?.[field.key]}
                        onChange={(value) =>
                          updateTier(index(), { [field.key]: value })
                        }
                      />
                    )}
                  </For>
                  <div class="col-span-full flex gap-3 @xl:contents">
                    <LadderCodecField
                      value={tier().codec}
                      defaultCodec={props.values.videoCodec}
                      error={rowErrors()?.codec}
                      class="flex-1"
                      onChange={(codec) => updateTier(index(), { codec })}
                    />
                    <LadderHdrField
                      tierName={tierNames()[index()]}
                      checked={tier().hdr}
                      onChange={(hdr) => updateTier(index(), { hdr })}
                    />
                  </div>
                  <div class="col-span-2 col-start-2 row-start-1 flex items-center justify-end gap-2 @xl:col-span-4 @[52rem]:contents">
                    <LadderPreviewRadio
                      name={ogRadioName}
                      checked={index() === ogIndex()}
                      onChange={() => setOgTier(index())}
                    />
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      onClick={() => removeTier(index())}
                      disabled={props.values.tiers.length <= 1}
                      aria-label={t("Remove tier")}
                      class="-mr-2.5 @[52rem]:mr-0"
                    >
                      <Trash2Icon />
                    </Button>
                  </div>
                  <Show when={rowErrors() && firstTierError(rowErrors())}>
                    {(message) => (
                      <p class="text-destructive text-2xs col-span-full">
                        {message()}
                      </p>
                    )}
                  </Show>
                </div>
              )
            }}
          </For>
        </div>
      </div>
      <p class="text-foreground-dim text-sm leading-5">
        {t(
          "Existing clips update in the background. Only new or changed tiers are encoded.",
        )}
      </p>
      <Show when={props.validation.formMessage}>
        {(message) => (
          <Callout tone="destructive" class="text-xs">
            <TriangleAlertIcon />
            {message()}
          </Callout>
        )}
      </Show>
    </SettingsSubsection>
  )
}

function LadderHeader() {
  return (
    <div
      class={cn(
        "bg-surface-raised text-foreground-muted hidden gap-3 px-3 py-3 text-xs font-medium @[52rem]:grid",
        LADDER_TABLE_CLASS,
      )}
    >
      <span>{t("Rendition")}</span>
      <For each={TIER_FIELDS}>{(field) => <span>{t(field.label)}</span>}</For>
      <span>{t("Codec")}</span>
      <span class="text-center">HDR</span>
      <span class="text-center">{t("Link preview")}</span>
      <span class="sr-only">{t("Remove tier")}</span>
    </div>
  )
}

function LadderField(props: {
  field: (typeof TIER_FIELDS)[number]
  value: number
  error?: string
  onChange: (value: number) => void
}) {
  const id = createUniqueId()
  return (
    <LadderFieldFrame id={id} label={t(props.field.label)}>
      <InputGroup>
        <InputGroupInput
          id={id}
          type="number"
          inputmode="numeric"
          min={props.field.min}
          max={props.field.max}
          value={Number.isNaN(props.value) ? "" : props.value}
          aria-invalid={props.error ? "true" : undefined}
          class="pr-0 text-right font-mono tabular-nums"
          onInput={(event) =>
            props.onChange(parseNumberInput(event.currentTarget.value))
          }
        />
        <InputGroupAddon align="inline-end">
          <InputGroupText>{t(props.field.unit)}</InputGroupText>
        </InputGroupAddon>
      </InputGroup>
    </LadderFieldFrame>
  )
}

function LadderCodecField(props: {
  value: VideoCodec | null
  defaultCodec: VideoCodec
  error?: string
  class?: string
  onChange: (codec: VideoCodec | null) => void
}) {
  const id = createUniqueId()
  return (
    <LadderFieldFrame id={id} label={t("Codec")} class={props.class}>
      <Select
        value={props.value ?? "default"}
        onValueChange={(next) => {
          if (next === "default") return props.onChange(null)
          const codec = TRANSCODE_VIDEO_CODECS.find((option) => option === next)
          if (codec) props.onChange(codec)
        }}
      >
        <SelectTrigger
          id={id}
          size="sm"
          aria-invalid={props.error ? "true" : undefined}
          class="w-full"
        >
          <SelectValue>
            {codecLabel(props.value, props.defaultCodec)}
          </SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="default">
            {codecLabel(null, props.defaultCodec)}
          </SelectItem>
          <For each={TRANSCODE_VIDEO_CODECS}>
            {(codec) => (
              <SelectItem value={codec}>{VIDEO_CODEC_LABELS[codec]}</SelectItem>
            )}
          </For>
        </SelectContent>
      </Select>
    </LadderFieldFrame>
  )
}

function LadderHdrField(props: {
  tierName: string
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  const id = createUniqueId()
  return (
    <LadderFieldFrame id={id} label="HDR">
      {/* As tall as the codec select, to center the switch on its line. */}
      <div class="flex h-8 items-center @[52rem]:justify-center">
        <Switch
          id={id}
          size="sm"
          aria-label={t("HDR for {tier}", { tier: props.tierName })}
          checked={props.checked}
          onCheckedChange={(checked) => props.onChange(checked)}
        />
      </div>
    </LadderFieldFrame>
  )
}

/** Labels a field in a card. The table's header row names the column instead. */
function LadderFieldFrame(props: {
  id: string
  label: string
  class?: string
  children?: JSX.Element
}) {
  return (
    <div class={cn("flex min-w-0 flex-col gap-1.5", props.class)}>
      <label
        for={props.id}
        class="text-foreground-muted truncate text-xs font-medium @[52rem]:hidden"
      >
        {props.label}
      </label>
      {props.children}
    </div>
  )
}

function LadderPreviewRadio(props: {
  name: string
  checked: boolean
  onChange: () => void
}) {
  return (
    <label
      class="group flex cursor-pointer items-center justify-center gap-2 rounded-md py-2 @[52rem]:py-0"
      title={props.checked ? t("Link preview") : t("Use as link preview")}
    >
      <span class="text-foreground-muted text-xs font-medium @[52rem]:hidden">
        {t("Link preview")}
      </span>
      <input
        type="radio"
        name={props.name}
        checked={props.checked}
        class="peer sr-only"
        aria-label={
          props.checked ? t("Link preview") : t("Use as link preview")
        }
        onChange={() => props.onChange()}
      />
      <span class="text-foreground-muted after:bg-accent peer-focus-visible:border-ring peer-focus-visible:ring-ring/50 peer-checked:border-accent-border relative inline-flex size-4 items-center justify-center rounded-full border border-neutral-500 transition-colors group-hover:border-neutral-600 peer-focus-visible:ring-3 after:size-2 after:rounded-full after:opacity-0 after:transition-opacity after:content-[''] peer-checked:after:opacity-100"></span>
    </label>
  )
}

function codecLabel(value: VideoCodec | null, defaultCodec: VideoCodec) {
  if (value) return VIDEO_CODEC_LABELS[value]
  return t("Default ({codec})", {
    codec: VIDEO_CODEC_LABELS[defaultCodec],
  })
}
