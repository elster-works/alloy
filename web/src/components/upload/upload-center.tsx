import { createSignal, For, Match, Show, Switch } from "solid-js"

import { t } from "@/i18n"
import { HEADER_ICON_BUTTON_CLASS_NAME } from "@/ui/components/app-header"
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/ui/components/popover"
import { CheckIcon, TriangleAlertIcon } from "@/ui/icons"

import { QueueItemRow } from "./queue-progress"
import {
  useUploadQueueSummary,
  type UploadQueueSummary,
} from "./use-upload-queue-summary"

const CORNER_GAP = 12

/** The header's status of the clips being uploaded; absent without any. */
export function UploadCenter() {
  const summary = useUploadQueueSummary()
  return (
    <Show when={summary()}>
      {(current) => <UploadStatus summary={current()} />}
    </Show>
  )
}

function UploadStatus(props: { summary: UploadQueueSummary }) {
  const [open, setOpen] = createSignal(false)
  const label = () => {
    const { label, progress } = props.summary
    return progress === null ? label : `${label} ${Math.round(progress)}%`
  }
  const finished = () =>
    props.summary.items.filter((item) => item.status === "published")

  return (
    <Popover open={open()} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label={t("Upload center: {label}", { label: label() })}
        title={label()}
        class={HEADER_ICON_BUTTON_CLASS_NAME}
      >
        <Switch fallback={<CheckIcon />}>
          <Match when={props.summary.activeCount > 0}>
            <ProgressRing
              progress={props.summary.progress}
              count={props.summary.activeCount}
            />
          </Match>
          <Match when={props.summary.failedCount > 0}>
            <TriangleAlertIcon class="text-warning" />
          </Match>
        </Switch>
      </PopoverTrigger>
      {/* Pinned to the window's corner, as far below the header as from the
          right edge, instead of following the button. */}
      <PopoverContent
        anchor="[data-slot=app-header]"
        align="end"
        alignOffset={CORNER_GAP}
        sideOffset={CORNER_GAP}
        collisionPadding={CORNER_GAP}
        class="border-border-strong max-h-[min(28rem,calc(100dvh-var(--header-h)-1.5rem))] w-[360px] origin-top-right gap-0 overflow-hidden border p-0 ring-0"
      >
        <div class="flex shrink-0 items-baseline justify-between gap-3 px-3 pt-3 pb-1.5">
          <PopoverTitle class="text-sm font-semibold">
            {t("Uploads")}
          </PopoverTitle>
          <Show when={finished().length > 0}>
            <button
              type="button"
              onClick={() => {
                for (const item of finished()) item.onDismiss?.()
              }}
              class="text-foreground-muted hover:text-foreground focus-visible:ring-ring rounded-sm text-xs font-medium transition-colors duration-[var(--duration-fast)] outline-none focus-visible:ring-2"
            >
              {t("Clear finished")}
            </button>
          </Show>
        </div>
        <div class="flex min-h-0 flex-1 flex-col overflow-y-auto p-1.5 pt-0">
          {/* Keyed by id: a progress tick rebuilds the item, not the row. */}
          <For each={props.summary.items} keyed={(item) => item.id}>
            {(item) => <QueueItemRow item={item()} />}
          </For>
        </div>
      </PopoverContent>
    </Popover>
  )
}

/** How many clips are in progress, inside a ring of how far they are. */
function ProgressRing(props: { progress: number | null; count: number }) {
  return (
    <span class="relative grid size-7 place-items-center">
      <svg
        viewBox="0 0 28 28"
        fill="none"
        stroke-width="2.5"
        aria-hidden="true"
        class={[
          "absolute inset-0 !size-full -rotate-90",
          {
            "animate-spin motion-reduce:animate-none": props.progress === null,
          },
        ]}
      >
        <circle cx="14" cy="14" r="12.5" class="stroke-foreground/15" />
        <circle
          cx="14"
          cy="14"
          r="12.5"
          pathLength="100"
          stroke-dasharray={`${props.progress ?? 25} 100`}
          class="stroke-accent transition-[stroke-dasharray] duration-300 ease-out motion-reduce:transition-none"
        />
      </svg>
      <span class="text-2xs font-semibold tabular-nums">
        {props.count > 99 ? "99+" : props.count}
      </span>
    </span>
  )
}
