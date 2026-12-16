import type { JSX } from "@solidjs/web"

import type { LoginSplashConfig } from "@/api/schema.gen"
import { LoginBackdrop } from "@/components/auth/login-backdrop"
import { AlloyLogo } from "@/ui/components/alloy-logo"
import { cn } from "@/ui/lib/utils"

interface AuthPageFrameProps {
  splash: LoginSplashConfig
  children?: JSX.Element
  fill?: boolean
}

export function AuthPageFrame(props: AuthPageFrameProps) {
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

      <div class="relative h-full overflow-y-auto">
        {/* Inside the scroller, so a long page scrolls it away instead of
            sliding its content underneath. */}
        <header class="absolute top-8 left-6 z-10 flex items-center sm:left-10">
          <a href="/" class="inline-flex items-center">
            <AlloyLogo showText size={36} />
          </a>
        </header>
        <div class="flex min-h-full items-center justify-center px-6 py-24 sm:px-10">
          <div class="w-full max-w-sm">{props.children}</div>
        </div>
      </div>
    </div>
  )
}
