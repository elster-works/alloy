import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import type { GameRef } from "@/api/schema.gen"
import type { ClipMetadataDraft } from "@/components/clip-editor/use-clip-metadata-draft"
import { GameCombobox } from "@/components/game/game-combobox"
import type { GameIdentificationState } from "@/components/upload/use-game-identification"
import { t } from "@/i18n"
import { CLIP_DESCRIPTION_MAX, CLIP_TITLE_MAX } from "@/lib/clip-fields"
import { Chip } from "@/ui/components/chip"
import { GameIcon } from "@/ui/components/game-icon"
import { Textarea } from "@/ui/components/textarea"
import { ChevronRightIcon, Gamepad2Icon, PencilIcon } from "@/ui/icons"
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
  return (
    <div class="flex min-w-0 flex-col gap-5">
      <div class="group relative min-w-0">
        <input
          value={props.draft.title()}
          onInput={(e) => props.draft.setTitle(e.currentTarget.value)}
          maxlength={CLIP_TITLE_MAX}
          disabled={props.disabled}
          placeholder={t("Untitled")}
          aria-label={t("Title")}
          aria-invalid={props.draft.titleInvalid() ? "true" : undefined}
          class={cn(
            "w-full border-b border-transparent bg-transparent pb-1.5 pr-7 text-lg font-semibold text-foreground",
            "outline-none transition-colors placeholder:text-foreground-faint",
            "focus-visible:border-border-strong",
            props.draft.titleInvalid() &&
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
      </div>

      <div class="group relative min-w-0">
        <Textarea
          value={props.draft.description()}
          onInput={(e) => props.draft.setDescription(e.currentTarget.value)}
          maxlength={CLIP_DESCRIPTION_MAX}
          disabled={props.disabled}
          rows={2}
          placeholder={t("Add a description…")}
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

      <ClipMetadataSection label={t("People")}>
        <PeoplePicker
          value={props.draft.mentions()}
          onChange={props.draft.setMentions}
          disabled={props.disabled}
        />
      </ClipMetadataSection>

      <ClipMetadataSection label={t("Hashtags")}>
        <HashtagPicker
          value={props.draft.tags()}
          onChange={props.draft.setTags}
          disabled={props.disabled}
        />
      </ClipMetadataSection>
    </div>
  )
}

export function ClipMetadataSection(props: {
  label: string
  children: JSX.Element
}) {
  return (
    <div class="flex flex-col gap-2">
      <span class="text-foreground-muted text-xs font-semibold">
        {props.label}
      </span>
      <div class="flex flex-wrap items-center gap-1.5">{props.children}</div>
    </div>
  )
}

function GamePickerChip(props: {
  value: GameRef | null
  onChange: (game: GameRef) => void
  disabled: boolean
}) {
  const [editing, setEditing] = createSignal(false)
  let root: HTMLDivElement | undefined

  useOutsideDismiss(
    () => root,
    editing,
    () => setEditing(false),
    (target) => target.closest("[data-slot=combobox-content]") !== null,
  )

  return (
    <div ref={(el) => (root = el)} class="w-56 max-w-full">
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
          onChange={(next) => {
            props.onChange(next)
            setEditing(false)
            // The combobox unmounts; keep focus on the chip that replaces it.
            queueMicrotask(() => root?.querySelector("button")?.focus())
          }}
          disabled={props.disabled}
        />
      </Show>
    </div>
  )
}
