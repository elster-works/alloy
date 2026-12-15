import type { JSX } from "@solidjs/web"

import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { publicConfig } from "@/lib/public-config"

/** The `(auth)` layout: the sign-in pages' frame and login splash. */
export default function AuthLayout(props: { children?: JSX.Element }) {
  return (
    <AuthPageFrame splash={publicConfig().loginSplash}>
      {props.children}
    </AuthPageFrame>
  )
}
