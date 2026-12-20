import { createSignal, For, Match, Show, Switch } from "solid-js"

import { t, tp } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { NumberBadge } from "@/ui/components/badge"
import { Button } from "@/ui/components/button"
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/ui/components/popover"
import { Spinner } from "@/ui/components/spinner"
import {
  ArrowRightIcon,
  CheckIcon,
  ListChecksIcon,
  TriangleAlertIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { GlobalUploadControl } from "./global-upload-control"
import { QueueItemRow, QueueProgressBar } from "./queue-progress"
import { useUploadQueueSummary } from "./use-upload-queue-summary"

/** Keep the file picker available while other clips transfer or encode. */
export function UploadCenter() {
  const [open, setOpen] = createSignal(false)
  const summary = useUploadQueueSummary()
  const activeCount = () => summary()?.activeCount ?? 0
  const failedCount = () => summary()?.failedCount ?? 0
  const itemCount = () => summary()?.items.length ?? 0
  const progress = () => summary()?.progress ?? null

  return (
    <div
      data-slot="upload-center"
      class="bg-popover border-border fixed right-[var(--app-content-padding)] bottom-6 z-30 flex items-center gap-1 rounded-full border p-1 shadow-lg"
    >
      <GlobalUploadControl variant="floating" />
      <Popover open={open()} onOpenChange={setOpen}>
        <PopoverTrigger
          render={(triggerProps) => (
            <button
              {...triggerProps}
              type="button"
              aria-label={
                summary()
                  ? t("Upload center: {label}", {
                      label: summary()?.label ?? "",
                    })
                  : t("Upload center")
              }
              title={t("Upload center")}
              class={cn(
                "relative inline-flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 overflow-hidden rounded-full px-3 text-sm font-semibold outline-none",
                "text-foreground transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
                "hover:bg-surface-raised data-open:bg-surface-raised",
                "focus-visible:ring-ring focus-visible:ring-offset-background focus-visible:ring-2 focus-visible:ring-offset-2",
              )}
            >
              <Switch fallback={<ListChecksIcon class="size-5" />}>
                <Match when={activeCount() > 0}>
                  <Spinner class="text-accent size-4" />
                </Match>
                <Match when={failedCount() > 0}>
                  <TriangleAlertIcon class="text-warning size-4" />
                </Match>
                <Match when={itemCount() > 0}>
                  <CheckIcon class="text-success size-5" />
                </Match>
              </Switch>
              <Show when={activeCount() > 0 || failedCount() > 0}>
                <span>{summary()?.label}</span>
              </Show>
              <Show when={activeCount() > 0 && progress() !== null}>
                <span class="text-foreground-dim tabular-nums">
                  {Math.round(progress() ?? 0)}%
                </span>
              </Show>
              <Show when={activeCount() > 1}>
                <NumberBadge aria-hidden="true">
                  {activeCount() > 99 ? "99+" : activeCount()}
                </NumberBadge>
              </Show>
              <Show when={activeCount() > 0}>
                {/* The pill's bottom edge doubles as the overall progress. */}
                <QueueProgressBar
                  value={progress() ?? 0}
                  indeterminate={progress() === null}
                  label={summary()?.label}
                  class="pointer-events-none absolute inset-x-0 bottom-0 [&>div]:h-0.5 [&>div]:rounded-none [&>div]:bg-transparent"
                />
              </Show>
            </button>
          )}
        />
        <PopoverContent
          align="end"
          side="top"
          sideOffset={10}
          class="max-h-[calc(100dvh-var(--header-h)-6rem)] w-[420px] max-w-[calc(100vw-2rem)] gap-0 overflow-hidden border p-0 ring-0"
        >
          <PopoverHeader>
            <PopoverTitle class="text-sm font-semibold">
              {t("Uploads")}
            </PopoverTitle>
            <div class="text-foreground-muted text-xs font-semibold tabular-nums">
              {itemCount() === 0
                ? t("empty")
                : tp(itemCount(), "{count} item", "{count} items")}
            </div>
          </PopoverHeader>
          <div class="max-h-[28rem] min-h-0 flex-1 overflow-y-auto px-2 py-2">
            <Show
              when={summary()}
              fallback={
                <div class="flex flex-col items-center justify-center gap-1 px-6 py-8 text-center">
                  <p class="text-foreground text-sm font-medium">
                    {t("Nothing in the queue")}
                  </p>
                  <p class="text-foreground-muted text-xs font-semibold">
                    {t("New uploads and processing jobs appear here.")}
                  </p>
                </div>
              }
            >
              {(current) => (
                <div class="flex flex-col">
                  {/* Keyed by id: a progress tick rebuilds the item, not the row. */}
                  <For each={current().items} keyed={(item) => item.id}>
                    {(item) => <QueueItemRow item={item()} />}
                  </For>
                </div>
              )}
            </Show>
          </div>
          <Show when={hasPermission("clips:read")}>
            <div class="border-border shrink-0 border-t p-2">
              <Button
                variant="ghost"
                size="sm"
                class="text-foreground-muted w-full justify-between"
                render={(linkProps) => (
                  <a
                    {...linkProps}
                    href="/library"
                    onClick={() => setOpen(false)}
                  >
                    <span>{t("Open library")}</span>
                    <ArrowRightIcon class="text-foreground-dim size-4" />
                  </a>
                )}
              />
            </div>
          </Show>
        </PopoverContent>
      </Popover>
    </div>
  )
}
