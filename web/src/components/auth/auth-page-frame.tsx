import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import type { LoginSplashConfig } from "@/api/schema.gen"
import { LoginBackdrop } from "@/components/auth/login-backdrop"
import { FunkbildLogo } from "@/ui/components/funkbild-logo"
import { cn } from "@/ui/lib/utils"

interface AuthPageFrameProps {
  splash: LoginSplashConfig
  children?: JSX.Element
  /** Fit inside a parent box (e.g. admin preview) instead of the full viewport. */
  fill?: boolean
  /**
   * `roomy` widens the panel slightly for multi-control screens like consent;
   * `wide` expands into a multi-column panel when many permissions are requested.
   */
  size?: "default" | "roomy" | "wide"
}

export function AuthPageFrame(props: AuthPageFrameProps) {
  const cardClass = () =>
    cn(
      "border-border bg-surface/92 w-full overflow-hidden rounded-lg border p-6 shadow-lg backdrop-blur-xl sm:p-7",
      props.size === "wide"
        ? "max-w-[26rem] md:max-w-[46rem]"
        : props.size === "roomy"
          ? "max-w-[26rem]"
          : "max-w-[23rem]",
    )

  return (
    <div
      class={cn(
        "relative isolate w-full overflow-hidden bg-background text-foreground",
        props.fill ? "h-full min-h-full" : "h-dvh min-h-dvh",
      )}
    >
      <LoginBackdrop
        enabled={props.splash.enabled}
        blurPx={props.splash.blurPx}
        darkenOpacity={props.splash.darkenOpacity}
      />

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
            fallback={<div class={cardClass()}>{props.children}</div>}
          >
            <main class={cardClass()}>{props.children}</main>
          </Show>
        </div>
      </div>
    </div>
  )
}
