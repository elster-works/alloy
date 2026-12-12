import { createSignal } from "solid-js"

import { t } from "@/i18n"
import type { DesktopBridge } from "@/lib/desktop/bridge"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import { toast } from "@/ui/lib/toast"

export function DesktopReconnect(props: { host: DesktopBridge }) {
  const [pending, setPending] = createSignal(false)
  const connect = async () => {
    setPending(true)
    try {
      await props.host.openConnect()
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setPending(false)
    }
  }
  return (
    <>
      <h1 class="text-foreground mb-3 text-2xl font-semibold tracking-tight">
        {t("Sign in to Alloy Desktop")}
      </h1>
      <p class="text-foreground-muted mb-6">
        {t(
          "Select a server in the desktop app, then sign in using your browser.",
        )}
      </p>
      <Button
        type="button"
        size="lg"
        class="w-full"
        disabled={pending()}
        onClick={connect}
      >
        {t("Choose a server")}
      </Button>
    </>
  )
}
