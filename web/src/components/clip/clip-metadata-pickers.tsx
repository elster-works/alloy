import { Dynamic, type JSX } from "@solidjs/web"
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Show,
  type Accessor,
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
import { TintedAvatar } from "@/ui/components/avatar"
import { Chip } from "@/ui/components/chip"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import {
  AtSignIcon,
  ChevronRightIcon,
  HashIcon,
  type IconProps,
  XIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

/**
 * Calls `onDismiss` on a pointer press outside `root()` while `enabled()`,
 * unless `ignoreTarget` claims the pressed element.
 */
export function useOutsideDismiss(
  root: Accessor<HTMLElement | undefined>,
  enabled: Accessor<boolean>,
  onDismiss: () => void,
  ignoreTarget?: (target: Element) => boolean,
) {
  useEventListener(
    document,
    "pointerdown",
    (event) => {
      const target = event.target
      if (!(target instanceof Element)) return
      if (root()?.contains(target)) return
      if (ignoreTarget?.(target)) return
      onDismiss()
    },
    undefined,
    enabled,
  )
}

function useInlinePicker() {
  // `null` while the picker shows its chip; the typed text while it is open.
  const [draftState, setDraftState] = createSignal<string | null>(null)
  const open = () => draftState() !== null
  const draft = () => draftState() ?? ""
  const debouncedDraft = useDebouncedValue(draft, 200)
  let input: HTMLInputElement | undefined
  let root: HTMLDivElement | undefined

  // The input only mounts while the picker is open, so attaching it is the
  // moment to focus it (once it is in the document).
  const attachInput = (element: HTMLInputElement) => {
    input = element
    queueMicrotask(() => element.focus())
  }
  const setOpen = (next: boolean) => {
    setDraftState(next ? "" : null)
  }
  const setDraft = (next: string) => {
    setDraftState((current) => (current === null ? current : next))
  }

  useOutsideDismiss(
    () => root,
    open,
    () => setOpen(false),
  )

  return {
    open,
    draft,
    debouncedDraft,
    setDraft,
    setOpen,
    focusInput: () => input?.focus(),
    /**
     * Closes from the keyboard: the input unmounts, so focus returns to the
     * chip that opened it instead of falling to the page.
     */
    closeToChip: () => {
      setOpen(false)
      queueMicrotask(() => root?.querySelector("button")?.focus())
    },
    attachInput,
    attachRoot: (element: HTMLDivElement) => (root = element),
  }
}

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
  triggerLabel?: string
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
  const picker = useInlinePicker()
  const search = useSearchResults(
    picker.debouncedDraft,
    (q) => props.search(q),
    {
      get keepPrevious() {
        return !!props.freeText
      },
    },
  )
  const options = createMemo(() => search.items().filter(props.include))
  const active = useActiveOption(options)
  const listboxId = createUniqueId()
  const query = () => picker.debouncedDraft().trim()
  const listOpen = () =>
    picker.open() &&
    picker.debouncedDraft() === picker.draft() &&
    query().length > 0 &&
    options().length > 0
  const suggestion = () =>
    listOpen() ? options()[active.activeIndex()] : undefined
  const completion = () => {
    const current = suggestion()
    return current === undefined ? null : props.name(current)
  }

  function clearDraft() {
    picker.setDraft("")
    picker.focusInput()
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
      text.commit(picker.draft())
      clearDraft()
    } else if (text && key === "Backspace" && !picker.draft()) {
      text.removeLast()
    } else if (listOpen() && (key === "ArrowDown" || key === "ArrowUp")) {
      event.preventDefault()
      active.move(key === "ArrowDown" ? 1 : -1)
    } else if (key === "Escape") {
      event.preventDefault()
      picker.closeToChip()
    }
  }

  const renderInput = () => (
    <span
      class={cn(
        "flex h-8 w-full items-center gap-2 rounded-full border border-border bg-surface px-3 text-sm leading-4 font-medium text-foreground",
        "focus-within:border-accent-border focus-within:ring-2 focus-within:ring-accent-border/20",
        "[&_svg:not([class*='size-'])]:size-4",
        props.disabled && "opacity-60",
      )}
      title={props.title(completion(), query())}
    >
      <Dynamic component={props.icon} class="text-foreground-muted size-4" />
      <span class="relative min-w-0 flex-1">
        <Show when={completion()}>
          {(label) => (
            <span
              aria-hidden="true"
              class="pointer-events-none absolute inset-0 flex items-center overflow-hidden font-medium whitespace-pre"
            >
              <span class="invisible">{picker.draft()}</span>
              <span class="text-foreground-faint">
                {completionTail(picker.draft(), label())}
              </span>
            </span>
          )}
        </Show>
        <input
          ref={picker.attachInput}
          value={picker.draft()}
          onInput={(event) => {
            const typed = event.currentTarget.value
            // Even a rejected character must disappear when the draft stays the same.
            const next = props.freeText?.normalize(typed) ?? typed
            if (next !== typed) event.currentTarget.value = next
            picker.setDraft(next)
          }}
          onKeyDown={onKeyDown}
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
          class="placeholder:text-foreground-muted relative z-10 w-full bg-transparent text-sm leading-4 font-medium outline-none"
        />
      </span>
    </span>
  )

  return (
    <div ref={picker.attachRoot} class="relative w-56 max-w-full">
      <Show
        when={picker.open()}
        fallback={
          <Chip
            disabled={props.disabled}
            onClick={() => picker.setOpen(true)}
            class="flex w-full justify-start"
          >
            <Dynamic component={props.icon} />
            <span class="min-w-0 flex-1 truncate text-left">
              {props.triggerLabel ?? props.label}
            </span>
            <ChevronRightIcon class="text-foreground-faint" />
          </Chip>
        }
      >
        {renderInput()}
        <Show when={listOpen()}>
          <PickerListbox
            id={listboxId}
            options={options()}
            activeIndex={active.activeIndex()}
            onPick={pick}
            renderOption={(option) => (
              <>
                {props.renderIcon(option)}
                <span class="min-w-0 flex-1 truncate">
                  {props.name(option)}
                </span>
              </>
            )}
          />
        </Show>
      </Show>
    </div>
  )
}

function UserAvatar(props: { user: UserSummary; class?: string }) {
  return (
    <TintedAvatar
      size="sm"
      class={props.class}
      avatar={userAvatar(props.user)}
      alt={props.user.username}
      fallbackOnly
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
      <InlinePicker
        icon={AtSignIcon}
        triggerLabel={t("Tag people")}
        label={t("Search people")}
        placeholder={t("Search people...")}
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
      <InlinePicker
        icon={HashIcon}
        label={t("Add hashtag")}
        placeholder={t("Add hashtag...")}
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
    </>
  )
}
