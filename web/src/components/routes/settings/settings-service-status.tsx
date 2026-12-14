import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Badge } from "@/ui/components/badge"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { Spinner } from "@/ui/components/spinner"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import { RefreshCwIcon } from "@/ui/icons"

/** Slow probes leave the form editable. Only the latest result can update it. */
export function useServiceStatus<T>(load: () => Promise<T>) {
  const [status, setStatus] = createSignal<T | null>(null)
  const [error, setError] = createSignal<unknown>(null)
  const [checking, setChecking] = createSignal(true)
  let latest = 0

  function accept(value: T) {
    setStatus(() => value)
    setError(null)
  }

  async function check() {
    const request = ++latest
    setChecking(true)
    try {
      const next = await load()
      if (request === latest) accept(next)
    } catch (cause) {
      if (request === latest) setError(() => cause)
    } finally {
      if (request === latest) setChecking(false)
    }
  }

  onSettled(() => {
    void check()
    return () => {
      latest++
    }
  })

  return { status, error, checking, check, accept }
}

export interface ServiceBadge {
  label: JSX.Element
  variant: "default" | "accent" | "danger"
  tooltip?: string
}

/** The refresh button reports its own result, even if a cached badge remains. */
export function SettingsServiceStatus(props: {
  badge: ServiceBadge | null
  error: unknown
  refreshLabel: string
  refreshPendingLabel: string
  refreshSuccessLabel: string
  failureLabel: string
  onRefresh: () => Promise<void>
}) {
  const { feedback, run } = useActionFeedback()
  const loading = () => props.badge === null && props.error === null
  const badge = createMemo<ServiceBadge>(() => {
    if (props.error !== null) {
      return {
        label: t("Unavailable"),
        variant: "danger",
        tooltip: errorMessage(props.error, props.failureLabel),
      }
    }
    return (
      props.badge ?? {
        label: (
          <>
            <Spinner class="size-3" />
            {props.refreshPendingLabel}
          </>
        ),
        variant: "default",
      }
    )
  })

  return (
    <div class="flex min-w-0 items-center gap-1.5">
      <Show
        when={badge().tooltip}
        fallback={
          <Badge variant={badge().variant} class="h-6">
            {badge().label}
          </Badge>
        }
      >
        {(tooltip) => (
          <Tooltip delay={150}>
            <TooltipTrigger
              render={(triggerProps) => (
                <Badge
                  {...triggerProps}
                  tabindex={0}
                  variant={badge().variant}
                  class="h-6 cursor-default"
                >
                  {badge().label}
                </Badge>
              )}
            />
            <TooltipContent class="leading-snug text-pretty">
              {tooltip()}
            </TooltipContent>
          </Tooltip>
        )}
      </Show>
      <Tooltip delay={150}>
        <TooltipTrigger
          render={(triggerProps) => (
            <FeedbackButton
              {...triggerProps}
              type="button"
              variant="secondary"
              size="icon-sm"
              class="shrink-0 rounded-md"
              aria-label={props.refreshLabel}
              state={feedback().state}
              pendingLabel={
                <span class="sr-only">{props.refreshPendingLabel}</span>
              }
              successLabel={
                <span class="sr-only">{props.refreshSuccessLabel}</span>
              }
              errorLabel={
                <span class="sr-only">
                  {feedback().message ?? t("Try again")}
                </span>
              }
              disabled={loading()}
              onClick={() => void run(props.onRefresh, props.failureLabel)}
            >
              <RefreshCwIcon />
            </FeedbackButton>
          )}
        />
        <TooltipContent>
          {feedback().message ?? props.refreshLabel}
        </TooltipContent>
      </Tooltip>
    </div>
  )
}
