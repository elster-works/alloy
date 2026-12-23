import type { JSX } from "@solidjs/web"
import { createSignal, createUniqueId, Show } from "solid-js"

import type { GameRef } from "@/api/schema.gen"
import type { ClipMetadataDraft } from "@/components/clip-editor/use-clip-metadata-draft"
import { GameCombobox } from "@/components/game/game-combobox"
import type { GameIdentificationState } from "@/components/upload/use-game-identification"
import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Chip } from "@/ui/components/chip"
import { GameIcon } from "@/ui/components/game-icon"
import { Textarea } from "@/ui/components/textarea"
import { ChevronRightIcon, Gamepad2Icon, PencilIcon, XIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  HashtagPicker,
  PeoplePicker,
  useOutsideDismiss,
} from "./clip-metadata-pickers"
import { GameIdentificationSuggestions } from "./game-identification-suggestions"

interface ClipMetadataEditorProps {
  draft: ClipMetadataDraft
  disabled: boolean
  /** Suggestions for a new upload, shown under the picker while no game is set. */
  gameIdentification?: GameIdentificationState
}

export function ClipMetadataEditor(props: ClipMetadataEditorProps) {
  const titleErrorId = createUniqueId()
  const descriptionErrorId = createUniqueId()
  const titleError = () => props.draft.errors().title
  const descriptionError = () => props.draft.errors().description
  return (
    <div class="flex min-w-0 flex-col gap-5">
      <div class="group relative min-w-0">
        <input
          value={props.draft.title()}
          onInput={(e) => props.draft.setTitle(e.currentTarget.value)}
          disabled={props.disabled}
          placeholder={t("Untitled")}
          aria-label={t("Title")}
          aria-invalid={titleError() ? "true" : undefined}
          aria-describedby={titleError() ? titleErrorId : undefined}
          class={cn(
            "w-full border-b border-transparent bg-transparent pb-1.5 pr-7 text-lg font-semibold text-foreground",
            "outline-none transition-colors placeholder:text-foreground-faint",
            "focus-visible:border-border-strong",
            titleError() &&
              "border-destructive placeholder:text-destructive/60 focus-visible:border-destructive",
            props.disabled && "opacity-60",
          )}
        />
        <Show when={!props.disabled}>
          <PencilIcon
            aria-hidden="true"
            class="text-foreground-faint pointer-events-none absolute top-0.5 right-0 size-4! shrink-0 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100"
          />
        </Show>
        <FieldError id={titleErrorId} message={titleError()} />
      </div>

      <div class="group relative min-w-0">
        <Textarea
          value={props.draft.description()}
          onInput={(e) => props.draft.setDescription(e.currentTarget.value)}
          disabled={props.disabled}
          rows={2}
          placeholder={t("Add a description…")}
          aria-invalid={descriptionError() ? "true" : undefined}
          aria-describedby={descriptionError() ? descriptionErrorId : undefined}
          class={cn(
            // Integer line height: a fractional one (22.75px) pushes the
            // pickers below onto a half pixel, where Chromium rounds input
            // text and chip text differently and the label jumps on edit.
            "min-h-0 resize-none rounded-none border-0 bg-transparent px-0 py-0 pr-7 text-sm leading-6",
            "hover:border-0 hover:bg-transparent focus-visible:border-0 focus-visible:bg-transparent focus-visible:ring-0",
          )}
        />
        <Show when={!props.disabled}>
          <PencilIcon
            aria-hidden="true"
            class="text-foreground-faint pointer-events-none absolute top-0 right-0 size-4! shrink-0 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100"
          />
        </Show>
        <FieldError id={descriptionErrorId} message={descriptionError()} />
      </div>

      <ClipMetadataSection label={t("Game")}>
        <GamePickerChip
          value={props.draft.game()}
          onChange={props.draft.setGame}
          disabled={props.disabled}
        />
        <Show
          when={
            !props.draft.game() && !props.disabled
              ? props.gameIdentification
              : null
          }
        >
          {(identification) => (
            <GameIdentificationSuggestions
              state={identification()}
              onSelect={props.draft.setGame}
            />
          )}
        </Show>
      </ClipMetadataSection>

      <ClipMetadataSection
        label={t("People")}
        error={props.draft.errors().mentions}
      >
        <PeoplePicker
          value={props.draft.mentions()}
          onChange={props.draft.setMentions}
          disabled={props.disabled}
        />
      </ClipMetadataSection>

      <ClipMetadataSection
        label={t("Hashtags")}
        error={props.draft.errors().tags}
      >
        <HashtagPicker
          value={props.draft.tags()}
          onChange={props.draft.setTags}
          disabled={props.disabled}
        />
      </ClipMetadataSection>
    </div>
  )
}

/** Why a field can't be saved, announced as soon as it applies. */
function FieldError(props: { id?: string; message: string | null }) {
  return (
    <Show when={props.message}>
      {(message) => (
        <p id={props.id} role="alert" class="text-destructive mt-1 text-xs">
          {message()}
        </p>
      )}
    </Show>
  )
}

export function ClipMetadataSection(props: {
  label: string
  error?: string | null
  children: JSX.Element
}) {
  return (
    <div class="flex flex-col gap-2">
      <span class="text-foreground-muted text-xs font-semibold">
        {props.label}
      </span>
      <div class="flex flex-wrap items-center gap-1.5">{props.children}</div>
      <FieldError message={props.error ?? null} />
    </div>
  )
}

function GamePickerChip(props: {
  value: GameRef | null
  onChange: (game: GameRef | null) => void
  disabled: boolean
}) {
  const [editing, setEditing] = createSignal(false)
  let picker: HTMLDivElement | undefined

  const inPicker = (target: Element) =>
    Boolean(picker?.contains(target)) ||
    target.closest("[data-slot=combobox-content]") !== null

  useOutsideDismiss(
    () => picker,
    editing,
    () => setEditing(false),
    inPicker,
  )

  // The control in use unmounts, so focus goes to the chip that replaces it.
  const focusChip = () =>
    queueMicrotask(() =>
      picker?.querySelector<HTMLElement>("[data-slot=chip]")?.focus(),
    )

  return (
    <div class="flex max-w-full min-w-0 items-center gap-1">
      <div
        ref={(el) => (picker = el)}
        class="w-56 min-w-0"
        onFocusOut={(event) => {
          // Tabbing out closes the picker, like a press outside. Text that was
          // only cleared or half typed goes with it and the game stays.
          const next = event.relatedTarget
          if (next instanceof Element && !inPicker(next)) setEditing(false)
        }}
      >
        <Show
          when={editing()}
          fallback={
            <Chip
              disabled={props.disabled}
              data-active={props.value ? "true" : undefined}
              onClick={() => setEditing(true)}
              class="flex w-full max-w-full justify-start"
            >
              <Show
                when={props.value}
                fallback={
                  <>
                    <Gamepad2Icon />
                    <span class="min-w-0 flex-1 truncate text-left">
                      {t("Add game")}
                    </span>
                  </>
                }
              >
                {(game) => (
                  <>
                    <GameIcon
                      src={game().iconUrl ?? game().logoUrl}
                      name={game().name}
                    />
                    <span class="min-w-0 flex-1 truncate text-left">
                      {game().name}
                    </span>
                  </>
                )}
              </Show>
              <ChevronRightIcon class="text-foreground-faint" />
            </Chip>
          }
        >
          <GameCombobox
            value={props.value}
            onChange={(game) => {
              // A slow pick can land after the user moved on; leave focus be.
              const picking = editing()
              props.onChange(game)
              setEditing(false)
              if (picking) focusChip()
            }}
            disabled={props.disabled}
          />
        </Show>
      </div>
      <Show when={props.value && !props.disabled}>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t("Remove game")}
          title={t("Remove game")}
          class="text-foreground-faint hover:text-foreground shrink-0 rounded-full"
          onClick={() => {
            props.onChange(null)
            setEditing(false)
            focusChip()
          }}
        >
          <XIcon />
        </Button>
      </Show>
    </div>
  )
}
