import type { JSX } from "@solidjs/web"
import { For, omit, Show } from "solid-js"

import mark from "@/ui/brand/mark.json"
import { cn } from "@/ui/lib/utils"

interface FunkbildLogoProps extends JSX.HTMLAttributes<HTMLSpanElement> {
  size?: number
  showText?: boolean
  textClassName?: string
  spacing?: number
}

function FunkbildLogo(props: FunkbildLogoProps) {
  const rest = omit(
    props,
    "size",
    "showText",
    "textClassName",
    "spacing",
    "class",
  )
  const size = () => props.size ?? 40

  return (
    <Show
      when={props.showText}
      fallback={
        <FunkbildLogoMark size={size()} class={props.class} {...rest} />
      }
    >
      <span
        class={cn("inline-flex items-center leading-none", props.class)}
        style={{ gap: `${props.spacing ?? 10}px` }}
        {...rest}
      >
        <FunkbildLogoMark size={size()} />
        <span
          class={cn(
            "inline-flex items-center font-extrabold tracking-tight text-foreground",
            props.textClassName,
          )}
          style={{
            "font-size": `${Math.round(size() * 0.72)}px`,
            height: `${size()}px`,
          }}
        >
          Funkbild
        </span>
      </span>
    </Show>
  )
}

// Glyph only, tinted with the theme accent; public/logo.svg adds a backdrop
// for icon contexts.
function FunkbildLogoMark(
  props: JSX.HTMLAttributes<HTMLSpanElement> & { size?: number },
) {
  const rest = omit(props, "size", "class", "style")
  const size = () => `${props.size ?? 40}px`

  return (
    <span
      role="img"
      aria-label={"Funkbild"}
      class={cn("block shrink-0 text-accent select-none", props.class)}
      style={{
        width: size(),
        height: size(),
        ...styleObject(props.style),
      }}
      {...rest}
    >
      <FunkbildMarkFigure class="block size-full" />
    </span>
  )
}

function styleObject(
  style: JSX.HTMLAttributes<HTMLSpanElement>["style"],
): JSX.CSSProperties {
  return typeof style === "object" ? style : {}
}

function FunkbildMarkFigure(props: { class?: string }) {
  return (
    <svg
      viewBox={mark.viewBox}
      aria-hidden="true"
      class={props.class}
      fill="none"
      stroke="currentColor"
      stroke-width={mark.strokeWidth}
      stroke-linejoin="round"
      stroke-linecap="round"
    >
      <For each={mark.paths}>{(d) => <path d={d} />}</For>
    </svg>
  )
}

export { FunkbildLogo }
