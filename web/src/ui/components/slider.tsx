import type { ComponentProps } from "@solidjs/web"
import {
  Slider as SliderPrimitive,
  SliderControl,
  SliderIndicator,
  SliderThumb,
  SliderTrack,
} from "@ui-sdk/solid/slider"
import { For, omit } from "solid-js"

import { useSettingRowLabelId } from "@/ui/components/setting-row-label"
import { cn } from "@/ui/lib/utils"

function SliderRoot(
  props: Omit<ComponentProps<typeof SliderPrimitive>, "class"> & {
    class?: string
    // `touch` grows the control's own box so the whole row — not just the
    // thumb's hit area — accepts a finger press.
    size?: "default" | "touch"
    "aria-label"?: string
    "aria-labelledby"?: string
  },
) {
  const rowLabelId = useSettingRowLabelId()
  const rest = omit(
    props,
    "class",
    "size",
    "min",
    "max",
    "aria-label",
    "aria-labelledby",
  )
  const thumbCount = () => {
    const value = props.value ?? props.defaultValue
    return Array.isArray(value) ? value.length : 1
  }
  const touch = () => props.size === "touch"
  const labelledBy = () =>
    props["aria-labelledby"] ?? (props["aria-label"] ? undefined : rowLabelId())

  return (
    <SliderPrimitive
      min={props.min ?? 0}
      max={props.max ?? 100}
      thumbAlignment="edge"
      class={cn(
        "data-[orientation=horizontal]:w-full data-[orientation=vertical]:h-full",
        props.class,
      )}
      {...rest}
    >
      <SliderControl
        class={cn(
          "relative flex w-full touch-none items-center select-none",
          "data-disabled:opacity-50",
          "data-[orientation=vertical]:h-full data-[orientation=vertical]:min-h-40 data-[orientation=vertical]:w-auto data-[orientation=vertical]:flex-col",
          touch() && "data-[orientation=horizontal]:h-9",
        )}
      >
        <SliderTrack
          class={cn(
            "relative grow rounded-full bg-white/20 select-none",
            touch()
              ? "data-[orientation=horizontal]:h-1.5 data-[orientation=horizontal]:w-full"
              : "data-[orientation=horizontal]:h-1 data-[orientation=horizontal]:w-full",
            "data-[orientation=vertical]:h-full data-[orientation=vertical]:w-1",
          )}
        >
          <SliderIndicator class="bg-accent rounded-full shadow-[0_0_8px_var(--accent-glow)] select-none data-[orientation=horizontal]:h-full data-[orientation=vertical]:w-full" />
          <For each={Array.from({ length: thumbCount() }, (_, index) => index)}>
            {(index) => (
              <SliderThumb
                index={index}
                aria-label={props["aria-label"]}
                aria-labelledby={labelledBy()}
                class={cn(
                  "bg-accent block shrink-0 rounded-full",
                  "transition-[box-shadow,scale] select-none",
                  touch()
                    ? "size-4 after:absolute after:-inset-3"
                    : "size-[10px] after:absolute after:-inset-2",
                  "hover:scale-110 hover:ring-4 hover:ring-accent-soft",
                  "has-focus-visible:ring-4 has-focus-visible:ring-accent-soft has-focus-visible:outline-none",
                  "active:scale-110 active:ring-4 active:ring-accent-soft data-dragging:scale-110 data-dragging:ring-4 data-dragging:ring-accent-soft",
                  "data-disabled:pointer-events-none data-disabled:opacity-50",
                )}
              />
            )}
          </For>
        </SliderTrack>
      </SliderControl>
    </SliderPrimitive>
  )
}

export { SliderRoot as Slider }
