import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Slider } from "@/ui/components/slider"
import { MinusIcon, PlusIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

/**
 * Zoom out, a zoom slider, zoom in and fit, for a view from `useImageZoom`
 * (`./image-zoom`). Apart from the hook so that a viewer can load the
 * slider only when it shows a screenshot.
 */
export function ImageZoomControls(props: {
  zoom: number
  onChange: (zoom: number) => void
  disabled?: boolean
  floating?: boolean
}) {
  return (
    <div
      role="group"
      aria-label={t("Zoom")}
      class={cn(
        "flex shrink-0 items-center gap-1",
        props.floating &&
          "rounded-full border border-white/15 bg-black px-2 py-1 text-white shadow-lg",
      )}
    >
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t("Zoom out")}
        disabled={props.disabled || props.zoom <= 1}
        onClick={() => props.onChange(props.zoom - 0.25)}
      >
        <MinusIcon />
      </Button>
      <div class="w-20 sm:w-24">
        <Slider
          aria-label={t("Zoom")}
          min={1}
          max={4}
          step={0.05}
          value={[props.zoom]}
          disabled={props.disabled}
          size="touch"
          onValueChange={(value: number | number[]) =>
            props.onChange(Array.isArray(value) ? (value[0] ?? 1) : value)
          }
        />
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t("Zoom in")}
        disabled={props.disabled || props.zoom >= 4}
        onClick={() => props.onChange(props.zoom + 0.25)}
      >
        <PlusIcon />
      </Button>
      <Button
        variant="ghost"
        size="sm"
        class="w-14 px-1 font-mono text-xs tabular-nums"
        aria-label={t("Fit image")}
        title={t("Fit image")}
        disabled={props.disabled}
        onClick={() => props.onChange(1)}
      >
        {Math.round(props.zoom * 100)}%
      </Button>
    </div>
  )
}
