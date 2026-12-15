import { revalidate } from "@solidjs/router"
import { createMemo, Errored, Loading, onSettled, Show } from "solid-js"

import type { StorageUsage } from "@/api/schema.gen"
import { t } from "@/i18n"
import { hasQueryEntry } from "@/lib/clip-query-cache"
import { formatBytes } from "@/lib/storage-format"
import { getStorageUsage } from "@/lib/user-queries"
import { Progress } from "@/ui/components/progress"
import { DatabaseIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

function quotaColors(ratio: number) {
  if (ratio >= 0.95) return { indicator: "bg-danger", text: "text-danger" }
  if (ratio >= 0.8) return { indicator: "bg-warning", text: "text-warning" }
  return { indicator: undefined, text: undefined }
}

export function storageMeter(usedBytes: number, quotaBytes: number | null) {
  const ratio =
    quotaBytes === null || quotaBytes <= 0 ? 0 : usedBytes / quotaBytes
  const used = formatBytes(usedBytes)
  return {
    label:
      quotaBytes === null
        ? t("{used} used", { used })
        : `${used} / ${formatBytes(quotaBytes)}`,
    pct: Math.min(100, Math.round(ratio * 100)),
    // Apply the warning thresholds before rounding the displayed percentage.
    ...quotaColors(ratio),
  }
}

type QuotaProps = { compact?: boolean; class?: string }

export function StorageQuota(props: QuotaProps) {
  // Reopening the account menu should reflect recent uploads and deletes,
  // without double-fetching on a cold cache.
  onSettled(() => {
    if (props.compact && hasQueryEntry(getStorageUsage)) {
      void revalidate(getStorageUsage.key)
    }
  })
  const usage = createMemo(() => getStorageUsage())
  const view = (value: StorageUsage | null) => (
    <StorageQuotaView usage={value} {...props} />
  )
  // Show zero usage until the request resolves, including on failure.
  return (
    <Errored fallback={view(null)}>
      <Loading fallback={view(null)}>{view(usage())}</Loading>
    </Errored>
  )
}

function StorageQuotaView(props: QuotaProps & { usage: StorageUsage | null }) {
  const meter = createMemo(() =>
    storageMeter(props.usage?.usedBytes ?? 0, props.usage?.quotaBytes ?? null),
  )
  return (
    <div
      class={cn(
        "flex flex-col",
        props.compact ? "gap-1.5" : "gap-3 py-4",
        props.class,
      )}
    >
      <div
        class={cn(
          "flex items-center justify-between",
          props.compact ? "gap-2" : "flex-wrap gap-3",
        )}
      >
        <Show
          when={props.compact}
          fallback={
            <>
              <div class="flex items-center gap-2 text-base font-medium">
                <DatabaseIcon class="text-accent size-5" />
                {t("Storage")}
              </div>
              <div
                class={cn(
                  "text-right text-lg font-semibold tabular-nums transition-colors",
                  meter().text,
                )}
              >
                {meter().label}
              </div>
            </>
          }
        >
          <span class="text-foreground-muted text-xs font-medium max-md:text-sm">
            {t("Storage")}
          </span>
          <span
            class={cn(
              "text-2xs text-foreground-faint tabular-nums max-md:text-xs transition-colors",
              meter().text,
            )}
          >
            {meter().label}
          </span>
        </Show>
      </div>
      <Show when={props.compact || props.usage?.quotaBytes != null}>
        <Progress
          class={props.compact ? undefined : "[&>div]:h-2"}
          value={meter().pct}
          indicatorClassName={meter().indicator}
          aria-label={t("Storage")}
        />
      </Show>
      <Show when={!props.compact}>
        <p class="text-foreground-dim text-sm leading-5">
          {t("Source clips count toward your quota. Encoded copies do not.")}
        </p>
      </Show>
    </div>
  )
}
