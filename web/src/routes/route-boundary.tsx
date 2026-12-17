import { useLocation } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createEffect, Errored, onSettled, Show } from "solid-js"

import {
  RouteErrorState,
  RouteNotFoundState,
} from "@/components/feedback/route-state"
import { removeBootSplash } from "@/lib/boot-splash"
import { isHttpNotFound } from "@/lib/http-not-found"
import { AppMain } from "@/ui/components/app-shell"

interface RouteBoundaryProps {
  /** "screen" for the root, "panel" inside the app shell. */
  variant: "screen" | "panel"
  /** Put the fallback in an `<AppMain>`, so it fills the shell's main area. */
  inShell?: boolean
  children: JSX.Element
}

/**
 * The error state for everything under a layout. A read that fails with the
 * API's 404 shows the not-found state (pages that want their own wording,
 * "Game not found", catch it in a boundary of their own); anything else
 * shows the error with Retry. Navigating away resets it.
 */
export function RouteBoundary(props: RouteBoundaryProps) {
  return <Errored fallback={failureView(props)}>{props.children}</Errored>
}

/** The `<Errored>` fallback; kept outside the component so it isn't remade. */
function failureView(props: RouteBoundaryProps) {
  return (error: () => unknown, reset: () => void) => (
    <ResetOnNavigation reset={reset}>
      <Show
        when={props.inShell}
        fallback={
          <RouteFailure error={error()} reset={reset} variant={props.variant} />
        }
      >
        <AppMain>
          <RouteFailure error={error()} reset={reset} variant={props.variant} />
        </AppMain>
      </Show>
    </ResetOnNavigation>
  )
}

function RouteFailure(props: {
  error: unknown
  reset: () => void
  variant: "screen" | "panel"
}) {
  // A failure before the first page rendered replaces the subtree that would
  // have ended the boot splash, which would then cover this screen.
  onSettled(() => removeBootSplash())
  return (
    <Show
      when={isHttpNotFound(props.error)}
      fallback={
        <RouteErrorState
          error={props.error}
          reset={props.reset}
          variant={props.variant}
        />
      }
    >
      <RouteNotFoundState variant={props.variant} />
    </Show>
  )
}

function ResetOnNavigation(props: {
  reset: () => void
  children: JSX.Element
}) {
  const location = useLocation()
  createEffect(
    () => location.pathname,
    () => props.reset(),
    { defer: true },
  )
  return props.children
}
