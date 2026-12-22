import type { JSX } from "@solidjs/web"
import { omit, Show } from "solid-js"

import mark from "@/ui/brand/mark.json"
import wordmark from "@/ui/brand/wordmark.json"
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
            "inline-flex items-center text-foreground",
            props.textClassName,
          )}
          style={{
            "font-size": `${Math.round(size() * 0.72)}px`,
            height: `${size()}px`,
          }}
        >
          <FunkbildWordmark />
        </span>
      </span>
    </Show>
  )
}

/** At this size and below, the regular mark's reflection blurs. */
const SMALL_MARK_MAX = 24

// Mark only, in the theme's text color with its signal color for the sun;
// public/logo.svg adds a backdrop for icon contexts.
function FunkbildLogoMark(
  props: JSX.HTMLAttributes<HTMLSpanElement> & { size?: number },
) {
  const rest = omit(props, "size", "class", "style")
  const size = () => props.size ?? 40
  const shape = () => (size() <= SMALL_MARK_MAX ? mark.small : mark.regular)

  return (
    <span
      role="img"
      aria-label={"Funkbild"}
      class={cn("block shrink-0 text-foreground select-none", props.class)}
      style={{
        width: `${size()}px`,
        height: `${size()}px`,
        ...styleObject(props.style),
      }}
      {...rest}
    >
      <svg viewBox={mark.viewBox} aria-hidden="true" class="block size-full">
        <path d={shape().ink} fill="currentColor" />
        <path d={shape().sun} class="fill-signal" />
      </svg>
    </span>
  )
}

function styleObject(
  style: JSX.HTMLAttributes<HTMLSpanElement>["style"],
): JSX.CSSProperties {
  return typeof style === "object" ? style : {}
}

/**
 * The name set in Elster Orbit as outlines (synced from
 * elster-works/alloy-brand), since the app doesn't ship that font. Sized in em
 * like the text it stands for. Hidden from screen readers: the mark beside it
 * already says the name.
 */
function FunkbildWordmark() {
  return (
    <svg
      viewBox={wordmark.viewBox}
      aria-hidden="true"
      class="block"
      style={{
        height: `${wordmark.heightEm}em`,
        width: `${wordmark.widthEm}em`,
      }}
      fill="currentColor"
    >
      <path d={wordmark.path} />
    </svg>
  )
}

export { FunkbildLogo }
