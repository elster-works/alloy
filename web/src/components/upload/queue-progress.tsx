import { Dynamic, type JSX } from "@solidjs/web"
// The design system's `Progress` has no slot for a track class, the value
// after the track, or an indeterminate sweep, which this bar needs, so it
// composes UI SDK's parts directly.
import {
  Progress,
  ProgressIndicator,
  ProgressTrack,
  ProgressValue,
} from "@ui-sdk/solid/progress"
import { Show } from "solid-js"

import type { EncodeStage, QueueClip } from "@/api/schema.gen"
import { t } from "@/i18n"
import { PRIVACY_BY_VALUE } from "@/lib/clip-fields"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import {
  CheckIcon,
  CopyIcon,
  ExternalLinkIcon,
  RefreshCwIcon,
  Trash2Icon,
  TriangleAlertIcon,
  XIcon,
} from "@/ui/icons"
import {
  CLIP_MEDIA_CLASS,
  CLIP_MEDIA_VIEWPORT_CLASS,
} from "@/ui/lib/media-frame"
import { cn } from "@/ui/lib/utils"

import type { QueueItem } from "./upload-queue-types"

/** The queue and editor show the same stage, even on a background re-encode. */
export function encodeProgress(
  row: Pick<
    QueueClip,
    | "status"
    | "encodeProgress"
    | "encodeStage"
    | "encodeTier"
    | "encodeTierIndex"
    | "encodeTierCount"
  >,
) {
  return {
    progress: Math.max(0, Math.min(100, Math.floor(row.encodeProgress))),
    label:
      row.status === "ready" && !row.encodeStage
        ? t("Re-encoding")
        : encodeStageLabel(row),
  }
}

export function encodeStageLabel(input: {
  encodeStage: EncodeStage | null
  encodeTier?: string | null
  encodeTierIndex?: number | null
  encodeTierCount?: number | null
}): string {
  switch (input.encodeStage) {
    case "downloading":
      return t("Downloading")
    case "encoding":
      if (input.encodeTier && input.encodeTierIndex && input.encodeTierCount) {
        return t("Encoding {tier} ({index}/{count})", {
          tier: input.encodeTier,
          index: input.encodeTierIndex,
          count: input.encodeTierCount,
        })
      }
      return t("Encoding")
    case "finalizing":
      return t("Finalizing")
    case "processing":
    default:
      return t("Processing")
  }
}

/** Thin progress bar with an optional right-aligned percentage. */
export function QueueProgressBar(props: {
  value: number
  indeterminate?: boolean
  showPercent?: boolean
  class?: string
  label?: string
  indicatorClassName?: string
}) {
  const clamped = () => Math.max(0, Math.min(100, Math.round(props.value)))
  return (
    <Progress
      value={props.indeterminate ? null : clamped()}
      aria-label={props.label}
      class={cn("flex min-w-0 items-center gap-2", props.class)}
    >
      <ProgressTrack class="bg-foreground/10 relative h-[3px] min-w-0 flex-1 overflow-hidden rounded-full">
        <Show
          when={props.indeterminate}
          fallback={
            <ProgressIndicator
              class={cn(
                "bg-accent h-full rounded-full transition-all duration-300 ease-out",
                props.indicatorClassName,
              )}
            />
          }
        >
          <span
            class={cn(
              "animate-indeterminate bg-accent absolute inset-y-0 left-0 w-1/3 rounded-full",
              props.indicatorClassName,
            )}
          />
        </Show>
      </ProgressTrack>
      <Show when={props.showPercent && !props.indeterminate}>
        <ProgressValue class="text-2xs text-foreground-faint w-8 shrink-0 text-right tabular-nums" />
      </Show>
    </Progress>
  )
}

/**
 * A single upload/download row: thumbnail, title, stage label + progress,
 * and the contextual actions the caller wired onto the item. Used by the
 * upload center's list; library cards use the bare
 * {@link QueueProgressBar} instead because their meta line is space-limited.
 */
export function QueueItemRow(props: {
  item: QueueItem
  /** Asks for confirmation before `item.onDelete` runs. */
  onDelete: (item: QueueItem) => void
}) {
  const failed = () => props.item.status === "failed"
  const showBar = () => props.item.status === "uploading"
  const tone = () => queueItemTone(props.item)
  const visibility = () =>
    props.item.privacy && PRIVACY_BY_VALUE[props.item.privacy]
  return (
    <article
      aria-label={props.item.title}
      class="border-border hover:bg-surface-raised/60 flex flex-col gap-2 rounded-md border-b px-2 py-2.5 transition-colors last:border-b-0"
    >
      {/* Actions that don't fit beside the title on a phone wrap below it. */}
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <QueueThumb item={props.item} />
        <div class="flex min-w-0 flex-1 basis-36 flex-col gap-1.5">
          <div class="text-foreground truncate text-sm leading-tight font-semibold tracking-[var(--tracking-tight)]">
            {props.item.title}
          </div>
          <div
            class={cn(
              "flex min-w-0 items-center gap-1.5 text-xs font-medium",
              tone().label,
            )}
          >
            <Show when={visibility()}>
              {(option) => (
                <Dynamic
                  component={option().icon}
                  class="size-3.5 shrink-0"
                  aria-hidden="true"
                />
              )}
            </Show>
            <span class="truncate">{props.item.label}</span>
            <Show when={showBar() && props.item.progress !== null}>
              <span class="shrink-0 font-semibold tabular-nums">
                {props.item.progress}%
              </span>
            </Show>
          </div>
        </div>
        <Show when={failed() && props.item.detail}>
          {(detail) => (
            <p
              title={detail()}
              class="text-destructive/90 line-clamp-3 basis-full text-xs leading-snug font-medium break-words md:order-last"
            >
              {detail()}
            </p>
          )}
        </Show>
        <div class="ml-auto flex shrink-0 items-center gap-0.5 empty:hidden">
          <QueueItemActions item={props.item} onDelete={props.onDelete} />
        </div>
      </div>
      <Show when={showBar()}>
        <QueueProgressBar
          value={props.item.progress ?? 0}
          indeterminate={props.item.progress === null}
          label={props.item.label}
          indicatorClassName={tone().bar}
        />
      </Show>
    </article>
  )
}

/** The clip the closed queue stands for, and how many more like it there are. */
export function QueueLead(props: { item: QueueItem; others: number }) {
  const active = () =>
    props.item.status !== "failed" && props.item.status !== "finished"
  return (
    <>
      <QueueThumb item={props.item} class="h-7 w-[calc(1.75rem*16/9)]" />
      <span class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="truncate text-sm leading-4 font-semibold tracking-[var(--tracking-tight)]">
          {props.item.title}
        </span>
        <span
          class={cn(
            "flex min-w-0 items-center gap-1 text-xs leading-4 font-medium",
            active()
              ? "text-foreground-muted"
              : queueItemTone(props.item).label,
          )}
        >
          <Show when={props.item.status === "failed"}>
            <TriangleAlertIcon class="size-3.5 shrink-0" />
          </Show>
          <Show when={props.item.status === "finished"}>
            <CheckIcon class="size-3.5 shrink-0" />
          </Show>
          <span class="truncate">{props.item.label}</span>
          <Show when={active() && props.item.progress !== null}>
            <span class="shrink-0 tabular-nums">{props.item.progress}%</span>
          </Show>
        </span>
        <Show when={active()}>
          <QueueProgressBar
            value={props.item.progress ?? 0}
            indeterminate={props.item.progress === null}
            label={props.item.label}
            class="[&>div]:h-0.5"
          />
        </Show>
      </span>
      <Show when={props.others > 0}>
        <span class="text-foreground-muted shrink-0 text-xs font-semibold tabular-nums">
          +{props.others}
        </span>
      </Show>
    </>
  )
}

function queueItemTone(item: QueueItem) {
  if (item.status === "failed") {
    return { label: "text-destructive", bar: "bg-destructive" }
  }
  if (item.status === "finished") {
    return { label: "text-success", bar: "bg-success" }
  }
  return { label: "text-accent", bar: "bg-accent" }
}

function QueueThumb(props: { item: QueueItem; class?: string }) {
  return (
    <div
      class={cn(
        CLIP_MEDIA_VIEWPORT_CLASS,
        "h-10 w-[calc(2.5rem*16/9)] shrink-0 rounded-sm",
        props.class,
      )}
    >
      <MediaPlaceholder
        seed={props.item.seed}
        blurHash={props.item.thumbBlurHash}
      />
      <Show when={props.item.thumbUrl}>
        {(src) => (
          <img
            src={src()}
            srcset={props.item.thumbSrcSet ?? undefined}
            sizes="72px"
            alt=""
            aria-hidden="true"
            class={CLIP_MEDIA_CLASS}
          />
        )}
      </Show>
    </div>
  )
}

function QueueItemActions(props: {
  item: QueueItem
  onDelete: (item: QueueItem) => void
}) {
  return (
    <>
      <Show when={props.item.onOpen}>
        {(onOpen) => (
          <QueueIconButton label={t("Open")} onClick={() => onOpen()()}>
            <ExternalLinkIcon />
          </QueueIconButton>
        )}
      </Show>
      <Show when={props.item.onCopyLink}>
        {(onCopy) => <QueueCopyButton onCopy={() => onCopy()()} />}
      </Show>
      <Show when={props.item.onRetry}>
        <QueueIconButton
          label={t("Retry")}
          onClick={() => props.item.onRetry?.()}
        >
          <RefreshCwIcon />
        </QueueIconButton>
      </Show>
      <Show when={props.item.onCancel}>
        <QueueIconButton
          label={t("Cancel")}
          onClick={() => props.item.onCancel?.()}
        >
          <XIcon />
        </QueueIconButton>
      </Show>
      <Show when={props.item.onDismiss}>
        {(onDismiss) => (
          <QueueIconButton
            label={t("Remove from queue")}
            onClick={() => onDismiss()()}
          >
            <XIcon />
          </QueueIconButton>
        )}
      </Show>
      <Show when={props.item.onDelete}>
        <QueueIconButton
          label={t("Delete clip")}
          onClick={() => props.onDelete(props.item)}
          destructive
        >
          <Trash2Icon />
        </QueueIconButton>
      </Show>
    </>
  )
}

function QueueCopyButton(props: { onCopy: () => Promise<void> }) {
  const feedback = useActionFeedback()
  const label = () => {
    const current = feedback.feedback()
    if (current.state === "success") return t("Copied")
    if (current.state === "error") return current.message
    return t("Copy link")
  }
  return (
    <FeedbackButton
      type="button"
      variant="ghost"
      size="icon-sm"
      state={feedback.feedback().state}
      pendingLabel={<span class="sr-only">{t("Copying…")}</span>}
      successLabel={<span class="sr-only">{t("Copied")}</span>}
      errorLabel={<span class="sr-only">{t("Try again")}</span>}
      aria-label={label()}
      title={label()}
      onClick={() => void feedback.run(props.onCopy, t("Couldn't copy link"))}
      class="text-foreground-muted hover:text-foreground size-7 max-md:size-9"
    >
      <CopyIcon />
    </FeedbackButton>
  )
}

function QueueIconButton(props: {
  label: string
  onClick: () => void
  children: JSX.Element
  destructive?: boolean
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-sm"
      aria-label={props.label}
      title={props.label}
      onClick={() => props.onClick()}
      class={cn(
        "text-foreground-muted size-7 max-md:size-9",
        props.destructive ? "hover:text-destructive" : "hover:text-foreground",
      )}
    >
      {props.children}
    </Button>
  )
}
