import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { usePageTitle } from "@/lib/page-title"
import { FunkbildLogo } from "@/ui/components/funkbild-logo"
import { HalftoneBackdrop } from "@/ui/components/halftone"
import { cn } from "@/ui/lib/utils"

/**
 * `roomy` widens the card slightly for multi-control screens like consent;
 * `wide` expands into a multi-column card when many permissions are requested.
 */
type SystemPageSize = "default" | "roomy" | "wide"

interface SystemPageProps {
  children?: JSX.Element
  /** Replaces the halftone waves. */
  backdrop?: JSX.Element
  /** Fit inside a parent box (e.g. admin preview) instead of the full viewport. */
  fill?: boolean
  size?: SystemPageSize
}

/**
 * The frame of every page outside the app shell (sign-in, setup, not found,
 * errors): the logo, a backdrop and one card in the middle.
 */
export function SystemPage(props: SystemPageProps) {
  return (
    <div
      class={cn(
        "relative isolate w-full overflow-hidden bg-background text-foreground",
        props.fill ? "h-full min-h-full" : "h-dvh min-h-dvh",
      )}
    >
      {props.backdrop ?? <HalftoneBackdrop />}

      <div class="relative z-10 h-full overflow-y-auto">
        {/* Inside the scroller, so a tall mobile page scrolls it away instead
            of sliding content underneath. */}
        <header
          class={cn(
            "absolute z-10 flex items-center",
            props.fill ? "top-4 left-4" : "top-8 left-6 sm:left-10",
          )}
        >
          <a href="/" class="inline-flex items-center">
            <FunkbildLogo showText size={props.fill ? 24 : 32} />
          </a>
        </header>

        <div
          class={cn(
            "flex min-h-full items-center justify-center px-4 sm:px-6",
            props.fill ? "pt-14 pb-6" : "pt-24 pb-[max(4rem,8vh)]",
          )}
        >
          <Show
            when={!props.fill}
            fallback={
              <SystemCard size={props.size}>{props.children}</SystemCard>
            }
          >
            <main class="flex w-full justify-center">
              <SystemCard size={props.size}>{props.children}</SystemCard>
            </main>
          </Show>
        </div>
      </div>
    </div>
  )
}

/** The same backdrop and card inside the app shell, filling its `AppMain`. */
export function SystemPanel(props: { children: JSX.Element }) {
  return (
    <div class="flex min-h-full items-center justify-center">
      <HalftoneBackdrop />
      <SystemCard>{props.children}</SystemCard>
    </div>
  )
}

function SystemCard(props: { size?: SystemPageSize; children?: JSX.Element }) {
  return (
    <div
      class={cn(
        "border-border bg-surface/92 relative w-full overflow-hidden rounded-lg border p-6 shadow-lg backdrop-blur-xl sm:p-7",
        props.size === "wide"
          ? "max-w-[26rem] md:max-w-[46rem]"
          : props.size === "roomy"
            ? "max-w-[26rem]"
            : "max-w-[23rem]",
      )}
    >
      {props.children}
    </div>
  )
}

/**
 * What the card holds: a heading and description over one step or choice. The
 * heading also names the document.
 */
export function SystemStep(props: {
  title: string
  description?: string
  children?: JSX.Element
}) {
  usePageTitle(() => props.title)

  return (
    <>
      <div class="mb-5">
        <h1 class="text-foreground text-xl font-semibold tracking-tight">
          {props.title}
        </h1>
        <Show when={props.description}>
          <p class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty break-words">
            {props.description}
          </p>
        </Show>
      </div>
      {props.children}
    </>
  )
}
