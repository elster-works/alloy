import type { JSX } from "@solidjs/web"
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
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { CopyIcon, RefreshCwIcon, XIcon } from "@/ui/icons"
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

/** One upload in the upload center: its picture, state and actions. */
export function QueueItemRow(props: { item: QueueItem }) {
  const failed = () => props.item.status === "failed"
  const active = () => !failed() && props.item.status !== "published"
  return (
    <article
      class={cn(
        "relative flex items-center gap-3 rounded-md p-1.5",
        props.item.onOpen &&
          "transition-colors duration-[var(--duration-fast)] hover:bg-foreground/6",
      )}
    >
      <QueueThumb item={props.item} />
      <div class="flex min-w-0 flex-1 flex-col gap-1">
        <Show
          when={props.item.onOpen}
          fallback={<span class={QUEUE_TITLE_CLASS}>{props.item.title}</span>}
        >
          {(onOpen) => (
            // Stretched over the row, below its other actions.
            <button
              type="button"
              title={t("Open")}
              onClick={() => onOpen()()}
              class={cn(
                QUEUE_TITLE_CLASS,
                "text-left outline-none after:absolute after:inset-0 after:rounded-md",
                "focus-visible:after:ring-ring focus-visible:after:ring-2",
              )}
            >
              {props.item.title}
            </button>
          )}
        </Show>
        <Show
          when={failed()}
          fallback={
            <>
              <div class="text-foreground-muted flex min-w-0 justify-between gap-2 text-xs">
                <span class="truncate">{props.item.label}</span>
                <Show when={active() && props.item.progress !== null}>
                  <span class="shrink-0 tabular-nums">
                    {props.item.progress}%
                  </span>
                </Show>
              </div>
              <Show when={active()}>
                <QueueProgressBar
                  value={props.item.progress ?? 0}
                  indeterminate={
                    props.item.progress === null &&
                    props.item.status !== "queued"
                  }
                  label={props.item.label}
                />
              </Show>
            </>
          }
        >
          <div
            class="text-destructive line-clamp-2 text-xs"
            title={props.item.detail}
          >
            {props.item.detail ?? props.item.label}
          </div>
        </Show>
      </div>
      <div class="relative flex shrink-0 items-center">
        <QueueItemActions item={props.item} />
      </div>
    </article>
  )
}

const QUEUE_TITLE_CLASS =
  "text-foreground truncate text-sm font-semibold tracking-[var(--tracking-tight)]"

const QUEUE_THUMB_CLASS = cn(
  CLIP_MEDIA_VIEWPORT_CLASS,
  "h-12 shrink-0 rounded-sm",
)

function QueueThumb(props: { item: QueueItem }) {
  return (
    <div
      class={cn(
        QUEUE_THUMB_CLASS,
        props.item.status === "failed" && "opacity-40 grayscale",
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
            sizes="86px"
            alt=""
            aria-hidden="true"
            class={CLIP_MEDIA_CLASS}
          />
        )}
      </Show>
    </div>
  )
}

function QueueItemActions(props: { item: QueueItem }) {
  return (
    <>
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
      class="text-foreground-muted hover:text-foreground size-7"
    >
      <CopyIcon />
    </FeedbackButton>
  )
}

function QueueIconButton(props: {
  label: string
  onClick: () => void
  children: JSX.Element
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-sm"
      aria-label={props.label}
      title={props.label}
      onClick={() => props.onClick()}
      class="text-foreground-muted hover:text-foreground size-7"
    >
      {props.children}
    </Button>
  )
}
