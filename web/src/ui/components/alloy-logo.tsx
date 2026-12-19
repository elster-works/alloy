import type { JSX } from "@solidjs/web"
import { For, omit, Show } from "solid-js"

import mark from "@/ui/brand/mark.json"
import wordmark from "@/ui/brand/wordmark.json"
import { cn } from "@/ui/lib/utils"

interface AlloyLogoProps extends JSX.HTMLAttributes<HTMLSpanElement> {
  size?: number
  showText?: boolean
  textClassName?: string
  spacing?: number
}

function AlloyLogo(props: AlloyLogoProps) {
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
      fallback={<AlloyLogoMark size={size()} class={props.class} {...rest} />}
    >
      <span
        class={cn("inline-flex items-center leading-none", props.class)}
        style={{ gap: `${props.spacing ?? 10}px` }}
        {...rest}
      >
        <AlloyLogoMark size={size()} />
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
          <AlloyWordmark />
        </span>
      </span>
    </Show>
  )
}

// Glyph only, tinted with the theme accent; public/logo.svg adds a backdrop
// for icon contexts.
function AlloyLogoMark(
  props: JSX.HTMLAttributes<HTMLSpanElement> & { size?: number },
) {
  const rest = omit(props, "size", "class", "style")
  const size = () => `${props.size ?? 40}px`

  return (
    <span
      role="img"
      aria-label={"alloy"}
      class={cn("block shrink-0 text-accent select-none", props.class)}
      style={{
        width: size(),
        height: size(),
        ...styleObject(props.style),
      }}
      {...rest}
    >
      <AlloyMarkFigure class="block size-full" />
    </span>
  )
}

function styleObject(
  style: JSX.HTMLAttributes<HTMLSpanElement>["style"],
): JSX.CSSProperties {
  return typeof style === "object" ? style : {}
}

function AlloyMarkFigure(props: { class?: string }) {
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

/**
 * "alloy" set in Mona Sans at weight 800, width 125%, tracking -0.035em, with
 * the font's kerning, as outlines (synced from elster-works/alloy-brand). The
 * UI font ships without its width axis, so the wordmark can't be live text.
 * Sized in em: its box is the text's advance and the font's ascent plus
 * descent, so it sits on the baseline the text had when centred in the same
 * line box.
 */
function AlloyWordmark() {
  return (
    <svg
      viewBox={wordmark.viewBox}
      role="img"
      aria-label={"alloy"}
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

export { AlloyLogo }
