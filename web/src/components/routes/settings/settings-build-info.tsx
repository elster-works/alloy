import { t } from "@/i18n"
import { cn } from "@/ui/lib/utils"

import { version as webVersion } from "../../../../../package.json"

/** The version of the loaded web build. */
export function SettingsBuildInfo(props: { class?: string }) {
  return (
    <div
      class={cn(
        "text-foreground-dim text-xs leading-relaxed break-words",
        props.class,
      )}
    >
      <p>{t("Funkbild Web {version}", { version: webVersion })}</p>
    </div>
  )
}
