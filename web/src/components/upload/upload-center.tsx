import { useLocation } from "@solidjs/router"
import {
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
} from "@ui-sdk/solid/collapsible"
import { createEffect, createSignal, For, Show } from "solid-js"

import { t } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { ChevronDownIcon, ChevronUpIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { GlobalUploadControl } from "./global-upload-control"
import { QueueItemRow, QueueLead } from "./queue-progress"
import type { QueueItem } from "./upload-queue-types"
import { useUploadQueueSummary } from "./use-upload-queue-summary"

/**
 * The file picker and the upload queue in the corner of every page, in one
 * container. The queue joins the picker only while it has something to
 * follow: the current clip sits beside the button, and the container grows
 * upwards to list the rest. A phone has the picker in its bottom bar
 * (`compact`), so there only the queue shows.
 */
export function UploadCenter(props: {
  compact: boolean
  /** Out of sight behind the upload editor, still following the queue. */
  hidden: boolean
}) {
  let shell: HTMLDivElement | undefined
  const [open, setOpen] = createSignal(false)
  const summary = useUploadQueueSummary()

  // Finished work stays on screen until the queue was opened, so its outcome
  // isn't missed. Then the queue leaves with the page: closing the
  // queue must not move a toast that the same tap is about to press.
  const location = useLocation()
  const unsettled = () => summary()?.unsettled ?? false
  const [following, setFollowing] = createSignal(false)
  let seen = false
  // A failure that nobody can retry or remove stays in the queue for good.
  const [seenFailures, setSeenFailures] = createSignal<ReadonlySet<string>>(
    new Set(),
  )
  const failures = () =>
    (summary()?.items ?? [])
      .filter((item) => item.status === "failed")
      .map((item) => item.id)
  createEffect(
    () => unsettled() || failures().some((id) => !seenFailures().has(id)),
    (now) => {
      if (!now) return
      seen = false
      setFollowing(true)
    },
  )
  createEffect(
    () => location.pathname,
    () => {
      if (seen) setFollowing(false)
    },
  )
  const changeOpen = (next: boolean) => {
    setOpen(next)
    if (next) return
    const current = failures()
    if (current.length > 0) {
      setSeenFailures((previous) => {
        const updated = new Set(previous)
        for (const id of current) updated.add(id)
        return updated
      })
    }
    if (!unsettled()) seen = true
  }

  const showQueue = () => summary() !== null && (unsettled() || following())

  // The queue can empty out, or the editor cover it, while it is open.
  createEffect(
    () => props.hidden || !showQueue(),
    (gone) => {
      if (gone) setOpen(false)
    },
  )
  // On the document, so an Escape used here doesn't reach the page's own
  // handlers on the window.
  useEventListener(
    document,
    "keydown",
    (event) => {
      if (event.key !== "Escape" || event.defaultPrevented) return
      event.preventDefault()
      changeOpen(false)
    },
    undefined,
    open,
  )
  // Capture sees the click before a row it removes has left the shell.
  useEventListener(
    document,
    "click",
    (event) => {
      if (event.target instanceof Node && shell?.contains(event.target)) return
      changeOpen(false)
    },
    true,
    open,
  )

  // The dialog outlives the queue, and the row it was opened from.
  const [deleting, setDeleting] = createSignal<QueueItem | null>(null)
  const [confirming, setConfirming] = createSignal(false)
  const askToDelete = (item: QueueItem) => {
    setDeleting(item)
    setConfirming(true)
    changeOpen(false)
  }

  return (
    <>
      <Show when={!props.hidden && (!props.compact || showQueue())}>
        <Collapsible
          ref={(element) => (shell = element)}
          data-slot="upload-center"
          open={open()}
          onOpenChange={changeOpen}
          class={cn(
            "fixed right-[var(--app-content-padding)] bottom-6 z-30 rounded-[27px] border max-md:bottom-[calc(var(--bottomnav-h)+env(safe-area-inset-bottom)+12px)]",
            // The shell keeps its box without a queue, so the picker stays put
            // when one arrives.
            showQueue()
              ? "bg-popover border-border w-[420px] max-w-[calc(100vw-2*var(--app-content-padding))] shadow-lg"
              : "border-transparent",
          )}
        >
          <Show when={showQueue()}>
            <CollapsiblePanel
              role="region"
              aria-label={t("Uploads")}
              class="h-(--collapsible-panel-height) overflow-hidden rounded-t-[26px] transition-[height] duration-[var(--duration-base)] ease-[var(--ease-out)] data-ending-style:h-0 data-starting-style:h-0 motion-reduce:transition-none"
            >
              <div class="max-h-[min(28rem,calc(100dvh-var(--header-h)-7rem))] overflow-y-auto px-2 py-2 max-md:max-h-[calc(100dvh-var(--header-h)-var(--bottomnav-h)-7rem)]">
                {/* Keyed by id: a progress tick rebuilds the item, not the row. */}
                <For each={summary()?.items ?? []} keyed={(item) => item.id}>
                  {(item) => (
                    <QueueItemRow item={item()} onDelete={askToDelete} />
                  )}
                </For>
              </div>
            </CollapsiblePanel>
          </Show>
          <div
            class={cn(
              "flex items-center gap-1 border-t p-1",
              open() ? "border-border" : "-mt-px border-transparent",
            )}
          >
            <Show when={showQueue()}>
              <Show when={open() && hasPermission("clips:read")}>
                <a
                  href="/library"
                  onClick={() => changeOpen(false)}
                  class="text-foreground-muted hover:text-foreground focus-visible:ring-ring inline-flex h-11 min-w-0 items-center rounded-full px-4 text-sm font-medium transition-colors duration-[var(--duration-fast)] outline-none focus-visible:ring-2"
                >
                  <span class="truncate">{t("Open library")}</span>
                </a>
              </Show>
              <CollapsibleTrigger
                aria-label={t("Upload center: {label}", {
                  label: summary()?.label ?? "",
                })}
                class={cn(
                  "text-foreground hover:bg-foreground/5 focus-visible:ring-ring flex h-11 items-center gap-2.5 rounded-full pr-3 text-left transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)] outline-none focus-visible:ring-2",
                  open()
                    ? "bg-foreground/5 ml-auto shrink-0 pl-3"
                    : "min-w-0 flex-1 pl-3.5",
                )}
              >
                <Show when={!open() && summary()}>
                  {(current) => (
                    <QueueLead
                      item={current().lead}
                      others={current().others}
                    />
                  )}
                </Show>
                <Show
                  when={open()}
                  fallback={
                    <ChevronUpIcon class="text-foreground-dim size-5 shrink-0" />
                  }
                >
                  <ChevronDownIcon class="size-5 shrink-0" />
                </Show>
              </CollapsibleTrigger>
            </Show>
            <Show when={!props.compact}>
              <GlobalUploadControl variant="floating" />
            </Show>
          </div>
        </Collapsible>
      </Show>
      <ConfirmDeleteDialog
        open={confirming()}
        onOpenChange={setConfirming}
        title={t("Delete this clip?")}
        description={t(
          '"{title}" will be removed from the server. This can\'t be undone.',
          { title: deleting()?.title ?? "" },
        )}
        confirmLabel={t("Delete clip")}
        pendingLabel={t("Deleting...")}
        fallbackError={t("Couldn't delete clip")}
        onConfirm={async () => {
          await deleting()?.onDelete?.()
        }}
      />
    </>
  )
}
