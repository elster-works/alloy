import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/ui/components/input-group"
import { SearchIcon, XIcon } from "@/ui/icons"

export function AdminCollectionToolbar(props: {
  count: JSX.Element
  label: string
  search: string
  onSearch: (value: string) => void
  children: JSX.Element
}) {
  let input: HTMLInputElement | undefined
  return (
    <div class="flex flex-wrap items-center justify-between gap-3">
      <span class="text-base font-semibold tabular-nums">{props.count}</span>
      <div class="flex w-full flex-wrap items-center gap-2 @xl/panel:w-auto @max-xl/panel:[&>button]:grow">
        <InputGroup class="min-w-40 flex-1 sm:h-9 @xl/panel:w-60 @xl/panel:flex-none">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            ref={(element) => (input = element)}
            value={props.search}
            onInput={(event) => props.onSearch(event.currentTarget.value)}
            placeholder={props.label}
            aria-label={props.label}
          />
          <Show when={props.search}>
            <InputGroupAddon align="inline-end">
              <InputGroupButton
                size="icon-xs"
                aria-label={t("Clear search")}
                onClick={() => {
                  props.onSearch("")
                  input?.focus()
                }}
              >
                <XIcon />
              </InputGroupButton>
            </InputGroupAddon>
          </Show>
        </InputGroup>
        {props.children}
      </div>
    </div>
  )
}
