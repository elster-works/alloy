import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import {
  SystemPage,
  SystemPanel,
  SystemStep,
} from "@/components/layout/system-page"
import { t } from "@/i18n"
import {
  canGoBackInBrowserHistory,
  goBackInBrowserHistory,
} from "@/lib/browser-url"
import { copyTextToClipboard } from "@/lib/clipboard"
import { messageFromUnknown } from "@/lib/error-message"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { ArrowLeftIcon, type IconProps } from "@/ui/icons"
import { Icon } from "@/ui/icons/icon"
import { buttonVariants } from "@/ui/lib/button-variants"

/** "screen" fills the viewport (no shell); "panel" sits inside the shell. */
type RouteStateVariant = "screen" | "panel"

interface RouteErrorStateProps {
  error: unknown
  /** Retries the failed view (an `<Errored>` fallback's `reset`). */
  reset: () => void
  variant?: RouteStateVariant
}

interface RouteNotFoundStateProps {
  variant?: RouteStateVariant
  title?: string
  description?: string
}

// Lucide "house"; local because the icon set has no use for it elsewhere.
function HomeIcon(props: IconProps) {
  return (
    <Icon {...props}>
      <path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8" />
      <path d="M3 10a2 2 0 0 1 .709-1.528l7-6a2 2 0 0 1 2.582 0l7 6A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
    </Icon>
  )
}

/** What an `<Errored>` boundary shows: the message, Retry and Copy error. */
function RouteErrorState(props: RouteErrorStateProps): JSX.Element {
  const message = () =>
    getErrorMessage(props.error) ?? t("This view failed to load.")
  const details = () => getErrorDetails(props.error)
  const copyFeedback = useActionFeedback()

  const copyErrorDetails = () =>
    copyFeedback.run(async () => {
      if (
        !(await copyTextToClipboard(details() ?? message(), {
          action: "copy route error details",
        }))
      ) {
        throw new Error(t("Couldn't copy error details"))
      }
    }, t("Couldn't copy error details"))

  return (
    <RouteStateFrame variant={props.variant ?? "screen"}>
      <SystemStep title={t("Something went wrong")}>
        <pre class="border-border bg-surface-sunken/45 text-foreground-muted max-h-32 overflow-auto rounded-md border px-3 py-2.5 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap">
          {message()}
        </pre>
        <div class="mt-5 grid grid-cols-2 gap-2.5">
          <FeedbackButton
            type="button"
            variant="secondary"
            size="lg"
            state={copyFeedback.feedback().state}
            pendingLabel={t("Copying…")}
            successLabel={t("Copied")}
            errorLabel={t("Try again")}
            title={copyFeedback.feedback().message}
            onClick={copyErrorDetails}
          >
            {t("Copy error")}
          </FeedbackButton>
          <Button
            type="button"
            variant="primary"
            size="lg"
            onClick={() => props.reset()}
          >
            {t("Retry")}
          </Button>
        </div>
      </SystemStep>
    </RouteStateFrame>
  )
}

/** Unknown URLs, and resources a page found missing (a 404 from the API). */
function RouteNotFoundState(props: RouteNotFoundStateProps): JSX.Element {
  const canGoBack = canGoBackInBrowserHistory()

  return (
    <RouteStateFrame variant={props.variant ?? "screen"}>
      <SystemStep
        title={props.title ?? t("Page not found")}
        description={
          props.description ??
          t("The page may have moved, been deleted, or never existed.")
        }
      >
        <div class="flex gap-2.5">
          <Show when={canGoBack}>
            <Button
              type="button"
              variant="secondary"
              size="lg"
              class="flex-1"
              onClick={() => goBackInBrowserHistory()}
            >
              <ArrowLeftIcon />
              {t("Go back")}
            </Button>
          </Show>
          <a
            href="/"
            class={buttonVariants({
              variant: "primary",
              size: "lg",
              class: "flex-1",
            })}
          >
            <HomeIcon />
            {t("Go home")}
          </a>
        </div>
      </SystemStep>
    </RouteStateFrame>
  )
}

function RouteStateFrame(props: {
  children: JSX.Element
  variant: RouteStateVariant
}) {
  return (
    <Show
      when={props.variant === "screen"}
      fallback={<SystemPanel>{props.children}</SystemPanel>}
    >
      <SystemPage>{props.children}</SystemPage>
    </Show>
  )
}

function getErrorDetails(cause: unknown): string | null {
  const message = getErrorMessage(cause)
  const stack = cause instanceof Error ? cause.stack : null
  const parts = [
    message ? `Message:\n${message}` : null,
    stack ? `Stack:\n${stack}` : null,
  ].filter(Boolean)

  return parts.length > 0 ? parts.join("\n\n") : null
}

function getErrorMessage(cause: unknown): string | null {
  return (
    messageFromUnknown(cause) ?? (cause instanceof Error ? cause.name : null)
  )
}

export { RouteErrorState, RouteNotFoundState }
