import { Dynamic, type JSX } from "@solidjs/web"
import { Show } from "solid-js"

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
import { cn } from "@/ui/lib/utils"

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
      <div class="flex w-full max-w-md flex-col items-start gap-4 text-left">
        <div class="flex w-full flex-col gap-2">
          <h1 class="text-foreground text-lg font-semibold tracking-tight">
            {t("Something went wrong")}
          </h1>
          <pre class="border-border bg-surface-raised text-foreground-muted max-h-32 overflow-auto rounded-lg border px-3 py-2 text-left font-mono text-xs leading-relaxed whitespace-pre-wrap">
            {message()}
          </pre>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <Button type="button" onClick={() => props.reset()}>
            {t("Retry")}
          </Button>
          <FeedbackButton
            type="button"
            variant="outline"
            state={copyFeedback.feedback().state}
            pendingLabel={t("Copying…")}
            successLabel={t("Copied")}
            errorLabel={t("Try again")}
            title={copyFeedback.feedback().message}
            onClick={copyErrorDetails}
          >
            {t("Copy error")}
          </FeedbackButton>
        </div>
      </div>
    </RouteStateFrame>
  )
}

/** Unknown URLs, and resources a page found missing (a 404 from the API). */
function RouteNotFoundState(props: RouteNotFoundStateProps): JSX.Element {
  const canGoBack = canGoBackInBrowserHistory()

  return (
    <RouteStateFrame variant={props.variant ?? "screen"}>
      <div class="flex w-full max-w-md flex-col items-start gap-4 text-left text-balance">
        <div class="flex w-full flex-col gap-1.5">
          <h1 class="text-foreground text-lg font-semibold tracking-tight">
            {props.title ?? t("Page not found")}
          </h1>
          <p class="text-foreground-muted text-sm leading-relaxed">
            {props.description ??
              t("The page may have moved, been deleted, or never existed.")}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <a href="/" class={buttonVariants({ variant: "outline" })}>
            <HomeIcon class="size-3.5" />
            {t("Go home")}
          </a>
          <Show when={canGoBack}>
            <Button
              type="button"
              variant="ghost"
              onClick={() => goBackInBrowserHistory()}
            >
              <ArrowLeftIcon class="size-3.5" />
              {t("Go back")}
            </Button>
          </Show>
        </div>
      </div>
    </RouteStateFrame>
  )
}

function RouteStateFrame(props: {
  children: JSX.Element
  variant: RouteStateVariant
}) {
  return (
    <Dynamic
      component={props.variant === "screen" ? "main" : "div"}
      class={cn(
        "flex w-full items-center justify-center bg-background text-foreground",
        props.variant === "screen" ? "min-h-[100svh] p-6" : "min-h-full py-16",
      )}
    >
      {props.children}
    </Dynamic>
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
