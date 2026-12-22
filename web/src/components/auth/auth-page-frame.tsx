import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import type { LoginSplashConfig } from "@/api/schema.gen"
import { LoginBackdrop } from "@/components/auth/login-backdrop"
import { SystemPage } from "@/components/layout/system-page"

type AuthPageFrameProps = Omit<
  ComponentProps<typeof SystemPage>,
  "backdrop"
> & { splash: LoginSplashConfig }

/** A system page over the backdrop the admin chose for signing in. */
export function AuthPageFrame(props: AuthPageFrameProps) {
  const rest = omit(props, "splash")
  return (
    <SystemPage
      {...rest}
      backdrop={
        <LoginBackdrop
          enabled={props.splash.enabled}
          blurPx={props.splash.blurPx}
          darkenOpacity={props.splash.darkenOpacity}
        />
      }
    />
  )
}
