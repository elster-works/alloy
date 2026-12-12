import type { JSX } from "@solidjs/web"

import { t } from "@/i18n"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import { InfoIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

/**
 * Quiet info button that keeps technical details out of the main layout until
 * hovered or focused.
 */
export function InfoTooltip(props: { children: JSX.Element; class?: string }) {
  return (
    <Tooltip delay={150}>
      <TooltipTrigger
        render={(triggerProps) => (
          <button
            {...triggerProps}
            type="button"
            aria-label={t("Info")}
            class={cn(
              "text-foreground-faint hover:text-foreground-muted focus-visible:ring-ring inline-flex size-4 shrink-0 items-center justify-center rounded-full transition-colors outline-none focus-visible:ring-2",
              props.class,
            )}
          >
            <InfoIcon class="size-3.5" />
          </button>
        )}
      />
      <TooltipContent class="leading-snug text-pretty">
        {props.children}
      </TooltipContent>
    </Tooltip>
  )
}
