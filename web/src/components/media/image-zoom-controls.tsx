import { t } from "@/i18n"
import { Slider } from "@/ui/components/slider"

import { ImageZoomButtons } from "./image-zoom"

/**
 * The zoom slider that sits between the buttons of `ImageZoomButtons`.
 * Apart from them so that a viewer loads the slider only for a screenshot
 * and keeps the buttons if that load fails.
 */
export function ImageZoomSlider(props: {
  zoom: number
  onChange: (zoom: number) => void
  disabled?: boolean
}) {
  return (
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
  )
}

/**
 * Zoom out, a zoom slider, zoom in and fit, for a view from `useImageZoom`
 * (`./image-zoom`).
 */
export function ImageZoomControls(props: {
  zoom: number
  onChange: (zoom: number) => void
  disabled?: boolean
  floating?: boolean
}) {
  return (
    <ImageZoomButtons
      zoom={props.zoom}
      onChange={props.onChange}
      disabled={props.disabled}
      floating={props.floating}
    >
      <ImageZoomSlider
        zoom={props.zoom}
        onChange={props.onChange}
        disabled={props.disabled}
      />
    </ImageZoomButtons>
  )
}
