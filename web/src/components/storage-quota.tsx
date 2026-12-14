import { revalidate } from "@solidjs/router"
import { createMemo, Errored, Loading, onSettled, Show } from "solid-js"

import type { StorageUsage } from "@/api/schema.gen"
import { t } from "@/i18n"
import { formatBytes } from "@/lib/storage-format"
import { getStorageUsage } from "@/lib/user-queries"
import { InfoTooltip } from "@/ui/components/info-tooltip"
import { Progress } from "@/ui/components/progress"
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
  // Reopening the account menu should reflect recent uploads and deletes.
  onSettled(() => {
    if (props.compact) return revalidate(getStorageUsage.key)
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
          props.compact ? "gap-2" : "gap-4",
        )}
      >
        <Show
          when={props.compact}
          fallback={
            <>
              <div class="flex min-w-0 items-center gap-1.5">
                <div class="text-sm font-medium">{t("Storage")}</div>
                <InfoTooltip>
                  {t(
                    "Source clips count toward your quota. Encoded copies do not.",
                  )}
                </InfoTooltip>
              </div>
              <div
                class={cn(
                  "shrink-0 text-right text-sm tabular-nums transition-colors",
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
      <Progress
        value={meter().pct}
        indicatorClassName={meter().indicator}
        aria-label={t("Storage")}
      />
    </div>
  )
}
