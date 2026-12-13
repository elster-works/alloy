import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { hasDesktopSlot } from "@/lib/desktop"
import { publicConfig } from "@/lib/public-config"

/** The `(auth)` layout: the sign-in pages' frame and login splash. */
export default function AuthLayout(props: { children?: JSX.Element }) {
  return (
    <AuthPageFrame splash={publicConfig().loginSplash}>
      <Show when={hasDesktopSlot("window-controls")}>
        <div class="desktop-titlebar absolute inset-x-0 top-0 z-10 flex h-9 justify-end">
          <div data-alloy-slot="window-controls" class="h-full shrink-0" />
        </div>
      </Show>
      {props.children}
    </AuthPageFrame>
  )
}
