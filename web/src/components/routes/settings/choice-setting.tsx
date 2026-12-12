import { For } from "solid-js"

import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/ui/components/select"
import { SettingRow } from "@/ui/components/setting-row"

export function ChoiceSetting<T extends string | number>(props: {
  title: string
  description?: string
  id: string
  value: T
  options: readonly T[]
  getOptionLabel: (option: T) => string
  onChange: (value: T) => void
}) {
  return (
    <SettingRow
      title={props.title}
      description={props.description}
      htmlFor={props.id}
      align={props.description ? "start" : "center"}
      stack
    >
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
