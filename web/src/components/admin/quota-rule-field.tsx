import { For, Show } from "solid-js"

import type { StorageQuotaMode } from "@/api/schema.gen"
import { t } from "@/i18n"
import { Field, FieldDescription, FieldLabel } from "@/ui/components/field"
import { Input } from "@/ui/components/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"

const MODES: readonly StorageQuotaMode[] = ["inherit", "limit", "unlimited"]

export function QuotaRuleField(props: {
  id: string
  label: string
  inheritLabel: string
  description?: string
  mode: StorageQuotaMode
  quotaGiB: string
  disabled?: boolean
  onModeChange: (mode: StorageQuotaMode) => void
  onQuotaGiBChange: (value: string) => void
}) {
  function modeLabel(mode: StorageQuotaMode): string {
    switch (mode) {
      case "inherit":
        return props.inheritLabel
      case "limit":
        return t("Custom limit")
      case "unlimited":
        return t("Unlimited")
    }
  }

  return (
    <Field>
      <FieldLabel id={`${props.id}-label`} for={`${props.id}-mode`}>
        {props.label}
      </FieldLabel>
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Select
          value={props.mode}
          onValueChange={(next) => {
            if (next === "inherit" || next === "limit" || next === "unlimited")
              props.onModeChange(next)
          }}
        >
          <SelectTrigger
            id={`${props.id}-mode`}
            disabled={props.disabled}
            class="w-full sm:w-52"
          >
            <SelectValue>{modeLabel(props.mode)}</SelectValue>
          </SelectTrigger>
          <SelectContent align="start">
            <For each={MODES}>
              {(mode) => (
                <SelectItem value={mode}>{modeLabel(mode)}</SelectItem>
              )}
            </For>
          </SelectContent>
        </Select>
        <Show when={props.mode === "limit"}>
          <div class="flex flex-1 items-center gap-2">
            <Input
              id={`${props.id}-gib`}
              // The field's label belongs to the select. The amount is named
              // by it and the unit beside the number.
              aria-labelledby={`${props.id}-label ${props.id}-unit`}
              type="number"
              inputmode="decimal"
              min={0}
              step="any"
              value={props.quotaGiB}
              placeholder="50"
              disabled={props.disabled}
              class="flex-1 text-right tabular-nums"
              onInput={(event) =>
                props.onQuotaGiBChange(event.currentTarget.value)
              }
            />
            <span
              id={`${props.id}-unit`}
              class="text-foreground-muted shrink-0 text-sm"
            >
              {t("GiB")}
            </span>
          </div>
        </Show>
      </div>
      <Show when={props.description}>
        {(desc) => <FieldDescription>{desc()}</FieldDescription>}
      </Show>
    </Field>
  )
}
