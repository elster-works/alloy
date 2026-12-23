import { createSignal, onSettled, Show } from "solid-js"

import type { GameRef } from "@/api/schema.gen"
import { GameCombobox, matchPercent } from "@/components/game/game-combobox"
import type { GameIdentificationState } from "@/components/upload/use-game-identification"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { isLocalGame, resolveGame } from "@/lib/game-queries"
import { GameIcon } from "@/ui/components/game-icon"
import { InputGroup, InputGroupButton } from "@/ui/components/input-group"
import { Spinner } from "@/ui/components/spinner"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { ChevronDownIcon, Gamepad2Icon, SparklesIcon, XIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

import { ClipMetadataSection } from "./clip-metadata-section"

/**
 * The game of a clip. Closed, the field shows the picked game, or for a new
 * upload the detection and then its best guess; pressed, it turns into the
 * search. The guess isn't the clip's game until "Use" makes it so. Every
 * state has the height of one field, so the form never moves.
 */
export function ClipGameField(props: {
  value: GameRef | null
  onChange: (game: GameRef | null) => void
  disabled: boolean
  /** Suggestions for a new upload. */
  identification?: GameIdentificationState
}) {
  const [editing, setEditing] = createSignal(false)
  const [accepting, setAccepting] = createSignal(false)
  let field: HTMLDivElement | undefined
  let disposed = false
  onSettled(() => () => {
    disposed = true
  })

  const pending = () => props.value === null && !props.disabled
  const identifying = () =>
    pending() && (props.identification?.identifying ?? false)
  const suggestion = () =>
    pending() ? props.identification?.suggestions[0] : undefined
  const suggestionLabel = () => {
    const current = suggestion()
    return current
      ? t("Suggested game: {name}, {percent}% match", {
          name: current.game.name,
          percent: matchPercent(current.confidence),
        })
      : undefined
  }

  const inField = (target: Element) =>
    Boolean(field?.contains(target)) ||
    target.closest("[data-slot=combobox-content]") !== null

  useEventListener(
    document,
    "pointerdown",
    (event) => {
      const { target } = event
      if (target instanceof Element && !inField(target)) setEditing(false)
    },
    undefined,
    editing,
  )

  // The control in use unmounts, so focus goes to the field that replaces it.
  const focusField = () =>
    queueMicrotask(() =>
      field
        ?.querySelector<HTMLElement>("[data-slot=input-group-control]")
        ?.focus(),
    )

  const accept = () => {
    const game = suggestion()?.game
    if (!game || accepting()) return
    const use = (row: GameRef) => {
      const hadFocus = field?.contains(document.activeElement) ?? false
      props.onChange(row)
      if (hadFocus && !editing()) focusField()
    }
    if (isLocalGame(game)) {
      use(game)
      return
    }
    setAccepting(true)
    resolveGame(game.id).then(
      (row) => {
        setAccepting(false)
        // A game picked, or an upload sent, in the meantime stands.
        if (!disposed && pending()) use(row)
      },
      (cause: unknown) => {
        setAccepting(false)
        toast.error(errorMessage(cause, t("Couldn't add game")))
      },
    )
  }

  return (
    <ClipMetadataSection
      label={t("Game")}
      status={
        <Show when={suggestion() && !editing()}>
          <span
            aria-hidden="true"
            class="text-foreground-faint animate-in fade-in-0 inline-flex items-center gap-1 text-xs"
          >
            <SparklesIcon class="size-3" />
            {t("Suggestion")}
          </span>
        </Show>
      }
    >
      <span role="status" class="sr-only">
        {identifying() ? t("Detecting game…") : suggestionLabel()}
      </span>
      <div
        ref={(element) => (field = element)}
        onFocusOut={(event) => {
          // Tabbing out closes the search, like a press outside. Text that was
          // only cleared or half typed goes with it and the game stays.
          const next = event.relatedTarget
          if (next instanceof Element && !inField(next)) setEditing(false)
        }}
      >
        <Show
          when={editing()}
          fallback={
            <InputGroup class="gap-2 pr-2.5 pl-3">
              <button
                type="button"
                data-slot="input-group-control"
                disabled={props.disabled}
                aria-label={
                  suggestionLabel() ?? props.value?.name ?? t("Add game")
                }
                onClick={() => setEditing(true)}
                class={cn(
                  "flex min-w-0 flex-1 items-center gap-2 text-left text-base leading-4 outline-none sm:text-sm",
                  // The whole field opens the search, around its buttons.
                  "after:absolute after:inset-0",
                  props.value ? "text-foreground" : "text-muted-foreground",
                )}
              >
                <Show
                  when={props.value ?? suggestion()?.game}
                  fallback={
                    <Show
                      when={identifying()}
                      fallback={
                        <>
                          <Gamepad2Icon class="size-4 shrink-0" />
                          <span class="truncate">{t("Add game")}</span>
                        </>
                      }
                    >
                      <SparklesIcon class="animate-sparkle size-4 shrink-0" />
                      <span class="animate-text-shimmer truncate">
                        {t("Detecting game…")}
                      </span>
                    </Show>
                  }
                >
                  {(game) => (
                    <>
                      <Show
                        when={!accepting()}
                        fallback={
                          <Spinner aria-hidden="true" class="size-4 shrink-0" />
                        }
                      >
                        <GameIcon
                          src={game().iconUrl ?? game().logoUrl}
                          name={game().name}
                        />
                      </Show>
                      <span class="truncate">{game().name}</span>
                    </>
                  )}
                </Show>
              </button>
              <Show when={suggestion()}>
                {(current) => (
                  <InputGroupButton
                    variant="primary"
                    aria-label={t("Use {name}", { name: current().game.name })}
                    aria-busy={accepting() ? "true" : undefined}
                    onClick={accept}
                    class="relative -mr-0.5 px-2 text-xs"
                  >
                    {t("Use")}
                  </InputGroupButton>
                )}
              </Show>
              <Show when={props.value && !props.disabled}>
                <InputGroupButton
                  size="icon-xs"
                  aria-label={t("Remove game")}
                  title={t("Remove game")}
                  onClick={() => {
                    props.onChange(null)
                    focusField()
                  }}
                  class="text-foreground-faint hover:text-foreground relative -mr-1"
                >
                  <XIcon />
                </InputGroupButton>
              </Show>
              <ChevronDownIcon
                aria-hidden="true"
                class="text-muted-foreground pointer-events-none size-4 shrink-0"
              />
            </InputGroup>
          }
        >
          <GameCombobox
            value={props.value}
            onChange={(game) => {
              // A slow pick can land after the user moved on; leave focus be.
              const picking = editing()
              props.onChange(game)
              setEditing(false)
              if (picking) focusField()
            }}
            disabled={props.disabled}
            suggestions={props.identification?.suggestions}
          />
        </Show>
      </div>
    </ClipMetadataSection>
  )
}
