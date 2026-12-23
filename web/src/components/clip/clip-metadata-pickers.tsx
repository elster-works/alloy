import { Dynamic, type JSX } from "@solidjs/web"
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Show,
  type Component,
} from "solid-js"

import type { UserSummary } from "@/api/schema.gen"
import { useActiveOption } from "@/hooks/use-active-option"
import { t } from "@/i18n"
import { sanitizeTag } from "@/lib/contracts"
import { currentUser } from "@/lib/session"
import { searchTags } from "@/lib/tag-queries"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import { useSearchResults } from "@/lib/use-search-results"
import { userAvatar } from "@/lib/user-display"
import { searchUsers } from "@/lib/user-queries"
import { PersonAvatar } from "@/ui/components/avatar"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/ui/components/input-group"
import { AtSignIcon, HashIcon, type IconProps, XIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

function pickerOptionId(listboxId: string, index: number): string {
  return `${listboxId}-option-${index}`
}

function PickerListbox<Option>(props: {
  id: string
  options: readonly Option[]
  activeIndex: number
  onPick: (option: Option) => void
  renderOption: (option: Option) => JSX.Element
}) {
  return (
    <div
      id={props.id}
      role="listbox"
      class="border-border-strong bg-surface-raised absolute top-full left-0 z-20 mt-1 max-h-56 w-full overflow-y-auto rounded-lg border p-1 shadow-md"
    >
      <For each={props.options}>
        {(option, index) => (
          <button
            id={pickerOptionId(props.id, index())}
            type="button"
            role="option"
            aria-selected={index() === props.activeIndex ? "true" : "false"}
            class={cn(
              "hover:bg-foreground/6 flex h-8 w-full items-center gap-2 rounded-md px-3 text-left text-sm",
              index() === props.activeIndex && "bg-foreground/6",
            )}
            onMouseDown={(event) => {
              event.preventDefault()
              props.onPick(option)
            }}
          >
            {props.renderOption(option)}
          </button>
        )}
      </For>
    </div>
  )
}

function completionTail(value: string, completion: string): string {
  if (!value) return completion
  if (!completion.toLowerCase().startsWith(value.toLowerCase())) return ""
  return completion.slice(value.length)
}

/** People require a match. Hashtags can also commit arbitrary typed text. */
function InlinePicker<Option>(props: {
  icon: Component<IconProps>
  label: string
  placeholder: string
  disabled: boolean
  search: (text: string) => Promise<readonly Option[]>
  include: (option: Option) => boolean
  name: (option: Option) => string
  renderIcon: (option: Option) => JSX.Element
  title: (completion: string | null, query: string) => string | undefined
  onPick: (option: Option) => void
  freeText?: {
    normalize: (value: string) => string
    commit: (value: string) => void
    removeLast: () => void
  }
}) {
  const [draft, setDraft] = createSignal("")
  const [focused, setFocused] = createSignal(false)
  const debouncedDraft = useDebouncedValue(draft, 200)
  let input: HTMLInputElement | undefined
  const search = useSearchResults(debouncedDraft, (q) => props.search(q), {
    get keepPrevious() {
      return !!props.freeText
    },
  })
  const options = createMemo(() => search.items().filter(props.include))
  const active = useActiveOption(options)
  const listboxId = createUniqueId()
  const query = () => debouncedDraft().trim()
  const listOpen = () =>
    focused() &&
    debouncedDraft() === draft() &&
    query().length > 0 &&
    options().length > 0
  const suggestion = () =>
    listOpen() ? options()[active.activeIndex()] : undefined
  const completion = () => {
    const current = suggestion()
    return current === undefined ? null : props.name(current)
  }

  function clearDraft() {
    setDraft("")
    input?.focus()
  }
  function pick(option: Option) {
    props.onPick(option)
    clearDraft()
  }

  function onKeyDown(event: KeyboardEvent) {
    const { key } = event
    const text = props.freeText
    const current = suggestion()
    // Enter accepts a suggested tag only after deliberate navigation.
    // Otherwise a near-match would silently replace the user's own tag.
    const accept =
      key === "Tab" ||
      key === "ArrowRight" ||
      (key === "Enter" && (!text || active.navigated()))
    if (accept && current !== undefined) {
      event.preventDefault()
      pick(current)
    } else if (text && (key === "Enter" || key === " " || key === ",")) {
      event.preventDefault()
      text.commit(draft())
      clearDraft()
    } else if (text && key === "Backspace" && !draft()) {
      text.removeLast()
    } else if (listOpen() && (key === "ArrowDown" || key === "ArrowUp")) {
      event.preventDefault()
      active.move(key === "ArrowDown" ? 1 : -1)
    } else if (key === "Escape" && draft()) {
      event.preventDefault()
      setDraft("")
    }
  }

  return (
    <div class="relative">
      <InputGroup title={props.title(completion(), query())}>
        <InputGroupAddon class="pl-3">
          <Dynamic component={props.icon} />
        </InputGroupAddon>
        <span class="relative h-full min-w-0 flex-1 pr-3 pl-2">
          <Show when={completion()}>
            {(label) => (
              <span
                aria-hidden="true"
                class="pointer-events-none absolute inset-0 flex items-center overflow-hidden pl-2 text-base whitespace-pre sm:text-sm"
              >
                <span class="invisible">{draft()}</span>
                <span class="text-foreground-faint">
                  {completionTail(draft(), label())}
                </span>
              </span>
            )}
          </Show>
          <InputGroupInput
            ref={(element) => (input = element)}
            value={draft()}
            onInput={(event) => {
              const typed = event.currentTarget.value
              // Even a rejected character must disappear when the draft stays the same.
              const next = props.freeText?.normalize(typed) ?? typed
              if (next !== typed) event.currentTarget.value = next
              setDraft(next)
            }}
            onKeyDown={onKeyDown}
            onFocus={() => setFocused(true)}
            onBlur={() => {
              setFocused(false)
              // Text left behind would look added. Switching windows also
              // blurs the input, but is no reason to drop what was typed.
              if (document.hasFocus()) setDraft("")
            }}
            disabled={props.disabled}
            placeholder={props.placeholder}
            aria-label={props.label}
            role="combobox"
            aria-autocomplete="list"
            aria-expanded={listOpen() ? "true" : "false"}
            aria-controls={listOpen() ? listboxId : undefined}
            aria-activedescendant={
              listOpen()
                ? pickerOptionId(listboxId, active.activeIndex())
                : undefined
            }
            class="placeholder:text-muted-foreground"
          />
        </span>
      </InputGroup>
      <Show when={listOpen()}>
        <PickerListbox
          id={listboxId}
          options={options()}
          activeIndex={active.activeIndex()}
          onPick={pick}
          renderOption={(option) => (
            <>
              {props.renderIcon(option)}
              <span class="min-w-0 flex-1 truncate">{props.name(option)}</span>
            </>
          )}
        />
      </Show>
    </div>
  )
}

/** What was picked, as removable pills under the field that adds more. */
function PickedList(props: { children: JSX.Element }) {
  return <div class="flex flex-wrap gap-1.5">{props.children}</div>
}

function UserAvatar(props: { user: UserSummary; class?: string }) {
  return (
    <PersonAvatar
      size="sm"
      class={props.class}
      avatar={userAvatar(props.user)}
      alt={props.user.username}
    />
  )
}

export function PeoplePicker(props: {
  value: UserSummary[]
  onChange: (next: UserSummary[]) => void
  disabled: boolean
}) {
  const selectedIds = createMemo(() => new Set(props.value.map((u) => u.id)))

  return (
    <>
      <InlinePicker
        icon={AtSignIcon}
        label={t("Search people")}
        placeholder={t("Tag people")}
        disabled={props.disabled}
        search={searchUsers}
        include={(user) =>
          !selectedIds().has(user.id) && user.id !== currentUser()?.id
        }
        name={(user) => user.username}
        renderIcon={(user) => <UserAvatar user={user} class="shrink-0" />}
        title={(name, query) =>
          name
            ? t("Press Enter to add {name}", { name })
            : query
              ? t("No inline match")
              : undefined
        }
        onPick={(user) => props.onChange([...props.value, user])}
      />
      <Show when={props.value.length > 0}>
        <PickedList>
          <For each={props.value} keyed={(user) => user.id}>
            {(user) => (
              <PersonChip
                user={user()}
                disabled={props.disabled}
                onRemove={() =>
                  props.onChange(props.value.filter((u) => u.id !== user().id))
                }
              />
            )}
          </For>
        </PickedList>
      </Show>
    </>
  )
}

function PersonChip(props: {
  user: UserSummary
  onRemove: () => void
  disabled: boolean
}) {
  const label = () => props.user.username

  return (
    <span
      class={cn(
        "inline-flex h-8 items-center gap-1.5 rounded-full border border-border bg-surface-raised py-0.5 pr-2 pl-1 text-sm text-foreground",
        props.disabled && "opacity-60",
      )}
    >
      <UserAvatar user={props.user} />
      <span class="max-w-[10rem] min-w-0 truncate font-medium">{label()}</span>
      <button
        type="button"
        aria-label={t("Remove {name}", { name: label() })}
        onClick={() => props.onRemove()}
        disabled={props.disabled}
        class="text-foreground-faint hover:text-foreground transition-colors"
      >
        <XIcon class="size-3.5" />
      </button>
    </span>
  )
}

export function HashtagPicker(props: {
  value: string[]
  onChange: (tags: string[]) => void
  disabled: boolean
}) {
  const selected = createMemo(() => new Set(props.value))
  const add = (raw: string) => {
    const tag = sanitizeTag(raw)
    if (tag && !selected().has(tag)) props.onChange([...props.value, tag])
  }

  return (
    <>
      <InlinePicker
        icon={HashIcon}
        label={t("Add hashtag")}
        placeholder={t("Add hashtag")}
        disabled={props.disabled}
        search={searchTags}
        include={(tag) => !selected().has(tag)}
        name={(tag) => tag}
        renderIcon={() => (
          <HashIcon class="text-foreground-faint size-3.5 shrink-0" />
        )}
        title={(tag) =>
          tag
            ? t("Press Tab to add #{tag}", { tag })
            : t("Type a tag and press Enter")
        }
        onPick={add}
        freeText={{
          normalize: sanitizeTag,
          commit: add,
          removeLast: () => {
            if (props.value.length) props.onChange(props.value.slice(0, -1))
          },
        }}
      />
      <Show when={props.value.length > 0}>
        <PickedList>
          <For each={props.value}>
            {(tag) => (
              <span
                class={cn(
                  "inline-flex h-8 items-center gap-1 rounded-full border border-border bg-surface-raised pr-2.5 pl-3 text-sm text-foreground",
                  props.disabled && "opacity-60",
                )}
              >
                {"#"}
                {tag}
                <button
                  type="button"
                  aria-label={t("Remove #{tag}", { tag })}
                  onClick={() =>
                    props.onChange(props.value.filter((other) => other !== tag))
                  }
                  disabled={props.disabled}
                  class="text-foreground-faint hover:text-foreground transition-colors"
                >
                  <XIcon class="size-3.5" />
                </button>
              </span>
            )}
          </For>
        </PickedList>
      </Show>
    </>
  )
}
