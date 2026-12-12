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
// table. All seven columns fit from 49rem up.
const LADDER_TABLE_CLASS =
  "@[49rem]:grid-cols-[7rem_6rem_5rem_7rem_minmax(10rem,1fr)_5.5rem_2rem] @[49rem]:items-center"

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
        "Tiers above the source resolution are skipped. Link preview is used for social embeds.",
      )}
      action={
        <Button
          type="button"
          variant="secondary"
          onClick={addTier}
          disabled={props.values.tiers.length >= 6}
          class="flex-1 @xl:flex-none"
        >
          <PlusIcon />
          {t("Add tier")}
        </Button>
      }
    >
      <div class="border-border @container overflow-hidden rounded-lg border">
        <LadderHeader />
        <div class="divide-border divide-y">
          <For each={props.values.tiers} keyed={(tier) => tier.id}>
            {(tier, index) => {
              const rowErrors = () => props.validation.rows[index()]
              // Below the table width a tier is a card: its name and row
              // controls on one line, then the fields. A phone gives the
              // codec its own line; a wider panel fits it beside the numbers.
              return (
                <div
                  class={cn(
                    "grid grid-cols-[1fr_1fr_1.25fr] gap-3 p-3 @xl:grid-cols-[1fr_1fr_1.25fr_2.25fr]",
                    LADDER_TABLE_CLASS,
                  )}
                >
                  <span class="bg-muted text-foreground-muted @[49rem]:text-2xs col-start-1 row-start-1 w-fit self-center rounded px-1.5 py-0.5 font-mono text-xs">
                    {Number.isFinite(tier().height)
                      ? tierNames()[index()]
                      : "–"}
                  </span>
                  <LadderField
                    label={t("Height")}
                    unit={t("px")}
                    min={144}
                    max={4320}
                    value={tier().height}
                    error={rowErrors()?.height}
                    onChange={(height) => updateTier(index(), { height })}
                  />
                  <LadderField
                    label={t("Max FPS")}
                    unit={t("fps")}
                    min={1}
                    max={240}
                    value={tier().maxFps}
                    error={rowErrors()?.maxFps}
                    onChange={(maxFps) => updateTier(index(), { maxFps })}
                  />
                  <LadderField
                    label={t("Max bitrate")}
                    unit={t("kbps")}
                    min={100}
                    max={100000}
                    value={tier().maxrateKbps}
                    error={rowErrors()?.maxrateKbps}
                    onChange={(maxrateKbps) =>
                      updateTier(index(), { maxrateKbps })
                    }
                  />
                  <LadderCodecField
                    value={tier().codec}
                    defaultCodec={props.values.videoCodec}
                    error={rowErrors()?.codec}
                    class="col-span-full @xl:col-span-1"
                    onChange={(codec) => updateTier(index(), { codec })}
                  />
                  {/* On the name's line in a card; the last two cells of a table row. */}
                  <div class="col-span-2 col-start-2 row-start-1 flex items-center justify-end gap-2 @xl:col-span-3 @[49rem]:contents">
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
                      class="-mr-2.5 @[49rem]:mr-0"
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
        "bg-muted text-foreground-muted hidden gap-3 px-3 py-2 text-xs font-medium @[49rem]:grid",
        LADDER_TABLE_CLASS,
      )}
    >
      <span>{t("Rendition")}</span>
      <span>{t("Height")}</span>
      <span>{t("Max FPS")}</span>
      <span>{t("Max bitrate")}</span>
      <span>{t("Codec")}</span>
      <span class="text-center">{t("Link preview")}</span>
      <span class="sr-only">{t("Remove tier")}</span>
    </div>
  )
}

function LadderField(props: {
  label: string
  unit: string
  value: number
  min: number
  max: number
  error?: string
  onChange: (value: number) => void
}) {
  const id = createUniqueId()
  return (
    <LadderFieldFrame id={id} label={props.label}>
      <InputGroup>
        <InputGroupInput
          id={id}
          type="number"
          inputmode="numeric"
          min={props.min}
          max={props.max}
          value={Number.isNaN(props.value) ? "" : props.value}
          aria-invalid={props.error ? "true" : undefined}
          class="pr-0 text-right font-mono tabular-nums"
          onInput={(event) =>
            props.onChange(parseNumberInput(event.currentTarget.value))
          }
        />
        <InputGroupAddon align="inline-end">
          <InputGroupText>{props.unit}</InputGroupText>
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
          class="w-full @[49rem]:w-fit"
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
        class="text-foreground-muted truncate text-xs font-medium @[49rem]:hidden"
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
      class="group flex cursor-pointer items-center justify-center gap-2 rounded-md py-2 @[49rem]:py-0"
      title={props.checked ? t("Link preview") : t("Use as link preview")}
    >
      <span class="text-foreground-muted text-xs font-medium @[49rem]:hidden">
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
