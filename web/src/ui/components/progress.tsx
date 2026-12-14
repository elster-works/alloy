import type { ComponentProps } from "@solidjs/web"
import {
  Progress as ProgressPrimitive,
  ProgressIndicator as ProgressIndicatorPrimitive,
  ProgressTrack as ProgressTrackPrimitive,
} from "@ui-sdk/solid/progress"
import { omit } from "solid-js"

import { cn, type WithClass } from "@/ui/lib/utils"

function ProgressRoot(
  props: WithClass<ComponentProps<typeof ProgressPrimitive>> & {
    indicatorClassName?: string
  },
) {
  const rest = omit(props, "class", "children", "indicatorClassName")
  return (
    <ProgressPrimitive
      class={cn("flex w-full flex-col gap-2", props.class)}
      {...rest}
    >
      {props.children}
      <ProgressTrackPrimitive class="relative h-[3px] w-full overflow-hidden rounded-full bg-neutral-200">
        <ProgressIndicatorPrimitive
          class={cn(
            "h-full bg-accent transition-all",
            props.indicatorClassName,
          )}
        />
      </ProgressTrackPrimitive>
    </ProgressPrimitive>
  )
}

export { ProgressRoot as Progress }
