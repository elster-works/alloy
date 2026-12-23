import { Dynamic } from "@solidjs/web"
import { createMemo, createSignal, For, Show, type Accessor } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import { useOwnClipAccess } from "@/components/clip/use-clip-access"
import { t, tp } from "@/i18n"
import type { ClipBatchOutcome } from "@/lib/clip-batches"
import { PRIVACY_BY_VALUE } from "@/lib/clip-fields"
import {
  type ClipRow,
  batchDeleteClips,
  batchUpdateClips,
} from "@/lib/clip-queries"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import {
  CheckIcon,
  ChevronDownIcon,
  EyeIcon,
  ListChecksIcon,
  Trash2Icon,
  XIcon,
} from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

export interface LibrarySelection {
  access: ReturnType<typeof useOwnClipAccess>
  /** Selected clips that the current filters still show. */
  ids: Accessor<ReadonlySet<string>>
  selecting: Accessor<boolean>
  /** Turns picking on without a pick yet, from the toolbar's Select. */
  setPicking: (on: boolean) => void
  toggle: (id: string) => void
  /** Takes clips a bulk action is done with out of the selection. */
  drop: (ids: readonly string[]) => void
  selectAll: () => void
  clear: () => void
}

/**
 * Which library clips are picked for a bulk action. Picks the filters hide
 * drop out, so an action only touches clips the grid shows.
 */
export function useLibrarySelection(
  rows: Accessor<ClipRow[]>,
): LibrarySelection {
  const access = useOwnClipAccess()
  const [picked, setPicked] = createSignal<ReadonlySet<string>>(new Set())
  const [picking, setPicking] = createSignal(false)
  const ids = createMemo(() => {
    const current = picked()
    const next = new Set<string>()
    for (const row of rows()) if (current.has(row.id)) next.add(row.id)
    return next
  })

  const toggle = (id: string) => {
    setPicked((previous) => {
      const next = new Set(previous)
      if (!next.delete(id)) next.add(id)
      return next
    })
  }
  const drop = (dropped: readonly string[]) => {
    setPicked((previous) => {
      const next = new Set(previous)
      for (const id of dropped) next.delete(id)
      return next
    })
  }
  const selecting = () => access.canManage() && (picking() || ids().size > 0)
  const clear = () => {
    setPicked(new Set<string>())
    setPicking(false)
  }

  useEventListener(window, "keydown", (event) => {
    // An open menu or dialog handles its own Escape (and prevents default).
    if (event.defaultPrevented) return
    if (event.key === "Escape" && selecting()) clear()
  })

  return {
    access,
    ids,
    selecting,
    setPicking,
    toggle,
    drop,
    selectAll: () => setPicked(new Set(rows().map((row) => row.id))),
    clear,
  }
}

/**
 * The pick layer over a library card's thumbnail: a ring once picked and,
 * while Select is on, a pick box and a cover that makes the whole thumbnail
 * toggle the pick instead of opening the editor. Pass it as the card's
 * thumbnail overlay so it covers the picture's own frame, which bleeds to
 * the screen edges on phones.
 */
export function ClipPickOverlay(props: {
  title: string
  selected: boolean
  selecting: boolean
  onToggle: () => void
}) {
  return (
    <>
      <Show when={props.selecting}>
        <button
          type="button"
          tabindex={-1}
          aria-hidden="true"
          onClick={() => props.onToggle()}
          class="absolute inset-x-0 top-0 z-20 aspect-video cursor-default md:rounded-lg"
        />
      </Show>
      <span
        aria-hidden="true"
        class={cn(
          "pointer-events-none absolute inset-x-0 top-0 z-20 aspect-video md:rounded-lg",
          "transition-shadow duration-[var(--duration-fast)] ease-[var(--ease-out)]",
          props.selected
            ? // The accent is black or white, so a contrasting line keeps the
              // ring visible on a picture of the same tone.
              "shadow-[inset_0_0_0_3px_var(--accent),inset_0_0_0_4.5px_var(--accent-foreground)]"
            : props.selecting && "bg-black/25",
        )}
      />
      <Show when={props.selecting}>
        <button
          type="button"
          role="checkbox"
          aria-checked={props.selected ? "true" : "false"}
          aria-label={t("Select {title}", { title: props.title })}
          onClick={() => props.onToggle()}
          class={cn(
            "absolute top-2 right-2 z-30 grid size-5 place-items-center rounded-full backdrop-blur-sm",
            "transition-[background-color,border-color] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
            props.selected
              ? "border-accent bg-accent text-accent-foreground border-2 shadow-[0_0_0_1.5px_var(--accent-foreground)]"
              : "border-[1.5px] border-white/80 bg-black/55 text-transparent shadow-[0_0_0_1px_oklch(0_0_0/0.4)] hover:border-white",
          )}
        >
          <CheckIcon class="size-3" stroke-width={3.5} />
        </button>
      </Show>
    </>
  )
}

const PRIVACY_CHOICES = Object.values(PRIVACY_BY_VALUE)

/** On phones the bar's actions keep only their icons, as square buttons. */
const BAR_ACTION_CLASS = "max-sm:w-9 max-sm:px-0"
const BAR_LABEL_CLASS = "max-sm:sr-only"
/** Phones drop the dividers between actions to fit the row. */
const BAR_DIVIDER_CLASS = "bg-border mx-1 h-5 w-px max-sm:hidden"

/** Says how many clips changed, how many did not, and why it stopped. */
function reportOutcome(
  action: ClipPrivacy | "delete",
  outcome: ClipBatchOutcome,
) {
  const done = outcome.done.length
  const failed = outcome.failed.length
  const unknown = outcome.unknown.length
  const succeeded =
    action === "delete"
      ? tp(done, "{count} clip deleted", "{count} clips deleted")
      : tp(
          done,
          "{count} clip set to {visibility}",
          "{count} clips set to {visibility}",
          { visibility: PRIVACY_BY_VALUE[action].label },
        )
  if (failed + unknown === 0) {
    toast.success(succeeded)
    return
  }
  const problems: string[] = []
  if (failed > 0) {
    problems.push(
      action === "delete"
        ? tp(
            failed,
            "Couldn't delete {count} clip",
            "Couldn't delete {count} clips",
          )
        : tp(
            failed,
            "Couldn't update {count} clip",
            "Couldn't update {count} clips",
          ),
    )
  }
  if (unknown > 0) {
    problems.push(
      tp(
        unknown,
        "Couldn't confirm the result for {count} clip",
        "Couldn't confirm the result for {count} clips",
      ),
    )
  }
  const [problem, ...details] = problems
  if (done > 0) details.push(succeeded)
  if (outcome.error !== null) details.push(errorMessage(outcome.error))
  toast.error(problem, { description: details.join(" · ") || undefined })
}

/** Bulk actions for the picked clips, floating over the bottom of the grid. */
export function LibrarySelectionBar(props: {
  selection: LibrarySelection
  total: number
}) {
  const [confirmOpen, setConfirmOpen] = createSignal(false)
  // How many clips the running action started with. The selection shrinks
  // as its batches finish.
  const [running, setRunning] = createSignal<number | null>(null)
  const busy = () => running() !== null
  const count = () => props.selection.ids().size

  // Finished clips leave the selection batch by batch. What stays selected
  // still needs the action, so running it again only repeats that.
  const apply = async (action: ClipPrivacy | "delete") => {
    const ids = Array.from(props.selection.ids())
    if (busy() || ids.length === 0) return
    setRunning(ids.length)
    const outcome =
      action === "delete"
        ? await batchDeleteClips(ids, props.selection.drop)
        : await batchUpdateClips(ids, action, props.selection.drop)
    setRunning(null)
    if (action === "delete") setConfirmOpen(false)
    reportOutcome(action, outcome)
    if (outcome.done.length === ids.length) props.selection.setPicking(false)
  }

  return (
    <Show when={props.selection.selecting()}>
      <div
        role="toolbar"
        data-slot="selection-bar"
        aria-label={t("Selected clips")}
        class={cn(
          "absolute bottom-6 left-1/2 z-40 flex -translate-x-1/2 items-center gap-1 rounded-xl border p-1.5 pl-4",
          "border-white/15 bg-surface-raised/95 shadow-[0_0_0_1px_oklch(0_0_0/0.6),0_24px_56px_-8px_oklch(0_0_0/0.95)] backdrop-blur-md",
          "animate-in fade-in-0 slide-in-from-bottom-2 duration-[var(--duration-base)]",
          "max-md:bottom-[calc(var(--bottomnav-h)+env(safe-area-inset-bottom)+12px)]",
          // A centred bar with labelled actions is wider than a phone, so
          // there it spans the content column with the count on the left.
          "max-sm:inset-x-[var(--app-content-padding)] max-sm:translate-x-0",
        )}
      >
        <span class="text-foreground min-w-0 truncate pr-2 text-sm font-semibold whitespace-nowrap tabular-nums max-sm:flex-1">
          {t("{count} selected", { count: count() })}
        </span>
        <Show when={count() < props.total}>
          <Button
            variant="ghost"
            class={BAR_ACTION_CLASS}
            onClick={() => props.selection.selectAll()}
          >
            <ListChecksIcon class="size-4" />
            <span class={BAR_LABEL_CLASS}>{t("Select all")}</span>
          </Button>
        </Show>
        <Show when={props.selection.access.canEdit()}>
          <span aria-hidden="true" class={BAR_DIVIDER_CLASS} />
          <DropdownMenu>
            <DropdownMenuTrigger
              render={(triggerProps) => (
                <Button
                  {...triggerProps}
                  variant="ghost"
                  class={BAR_ACTION_CLASS}
                  disabled={busy() || count() === 0}
                />
              )}
            >
              <EyeIcon class="size-4" />
              <span class={BAR_LABEL_CLASS}>{t("Visibility")}</span>
              <ChevronDownIcon class="size-4 max-sm:hidden" />
            </DropdownMenuTrigger>
            <DropdownMenuContent side="top" align="center" sideOffset={8}>
              <For each={PRIVACY_CHOICES}>
                {(option) => (
                  <DropdownMenuItem onSelect={() => void apply(option.value)}>
                    <Dynamic component={option.icon} />
                    {option.label}
                  </DropdownMenuItem>
                )}
              </For>
            </DropdownMenuContent>
          </DropdownMenu>
        </Show>
        <Show when={props.selection.access.canDelete()}>
          <span aria-hidden="true" class={BAR_DIVIDER_CLASS} />
          <Button
            variant="ghost"
            class={cn(
              "hover:bg-danger-soft text-[color-mix(in_oklab,var(--danger)_75%,white)] hover:text-[color-mix(in_oklab,var(--danger)_75%,white)]",
              BAR_ACTION_CLASS,
            )}
            disabled={busy() || count() === 0}
            onClick={() => setConfirmOpen(true)}
          >
            <Trash2Icon class="size-4" />
            <span class={BAR_LABEL_CLASS}>{t("Delete")}</span>
          </Button>
        </Show>
        <span aria-hidden="true" class="bg-border mx-1 h-5 w-px" />
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("Clear selection")}
          onClick={() => props.selection.clear()}
        >
          <XIcon class="size-4" />
        </Button>
      </div>
      <ConfirmActionDialog
        confirmVariant="destructive"
        open={confirmOpen() && props.selection.access.canDelete()}
        onOpenChange={setConfirmOpen}
        title={tp(
          running() ?? count(),
          "Delete {count} clip?",
          "Delete {count} clips?",
        )}
        description={t(
          "They will be removed from the server. This can't be undone.",
        )}
        confirmLabel={t("Delete clips")}
        pendingLabel={t("Deleting...")}
        pending={busy()}
        onConfirm={() => void apply("delete")}
      />
    </Show>
  )
}
