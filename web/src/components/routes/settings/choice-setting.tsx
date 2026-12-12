import { For } from "solid-js"

import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/ui/components/select"
import { SettingRow } from "@/ui/components/setting-row"

export interface ChoiceProps<T extends string | number> {
  id: string
  value: T
  options: readonly T[]
  getOptionLabel: (option: T) => string
  onChange: (value: T) => void
  disabled?: boolean
}

export function ChoiceSelect<T extends string | number>(
  props: ChoiceProps<T> & { class?: string; "aria-label"?: string },
) {
  return (
    <Select
      disabled={props.disabled}
      value={String(props.value)}
      onValueChange={(next) => {
        const option = props.options.find(
          (candidate) => String(candidate) === next,
        )
        if (option !== undefined) props.onChange(option)
      }}
    >
      <SelectTrigger
        id={props.id}
        size="sm"
        class={props.class}
        aria-label={props["aria-label"]}
      >
        <SelectValue class="min-w-0">
          <span class="truncate">{props.getOptionLabel(props.value)}</span>
        </SelectValue>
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
  )
}

export function ChoiceSetting<T extends string | number>(
  props: ChoiceProps<T> & {
    title: string
    description?: string
    compact?: boolean
  },
) {
  return (
    <SettingRow
      class={props.compact ? "py-2" : undefined}
      title={props.title}
      description={props.description}
      htmlFor={props.id}
      align={props.description ? "start" : "center"}
      stack={!props.compact}
    >
      <ChoiceSelect
        {...props}
        class={props.compact ? "w-40 @lg:w-48" : "w-full @lg:w-48"}
      />
    </SettingRow>
  )
}
