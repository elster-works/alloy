import { t } from "@/i18n"
import type { DesktopBridge } from "@/lib/desktop/bridge"
import { errorMessage } from "@/lib/error-message"
import { MinusIcon, SquareIcon, XIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

export function WindowControls(props: { host: DesktopBridge }) {
  const failed = (cause: unknown) => toast.error(errorMessage(cause))
  return (
    <div class="text-foreground-muted flex h-full shrink-0 items-stretch [-webkit-app-region:no-drag] [&_button]:grid [&_button]:w-11 [&_button]:place-items-center [&_svg]:size-4">
      <button
        type="button"
        class="hover:bg-surface-raised hover:text-foreground"
        aria-label={t("Minimize window")}
        onClick={() => props.host.minimizeWindow().catch(failed)}
      >
        <MinusIcon />
      </button>
      <button
        type="button"
        class="hover:bg-surface-raised hover:text-foreground"
        aria-label={t("Maximize or restore window")}
        onClick={() => props.host.toggleMaximizeWindow().catch(failed)}
      >
        <SquareIcon class="p-0.5" />
      </button>
      <button
        type="button"
        class="hover:bg-danger hover:text-white"
        aria-label={t("Hide window")}
        onClick={() => props.host.closeWindow().catch(failed)}
      >
        <XIcon />
      </button>
    </div>
  )
}
