import type { JSX } from "@solidjs/web"
import { omit, Show } from "solid-js"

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
      viewBox="-20.29 -18.29 292.57 292.57"
      aria-hidden="true"
      class={props.class}
      fill="none"
      stroke="currentColor"
      stroke-width={14}
      stroke-linejoin="round"
      stroke-linecap="round"
    >
      <path d="M32 160 L55 220 L157 172 L220 66 L163 36 L105 72 Z" />
      <path d="M32 160 L98 127 L157 172 M98 127 L163 36" />
    </svg>
  )
}

/**
 * "alloy" set in Mona Sans at weight 800, width 125%, tracking -0.035em, with
 * the font's kerning, as outlines. The UI font ships without its width axis,
 * so the wordmark can't be live text. Sized in em: its box is the text's
 * advance and the font's ascent plus descent, so it sits on the baseline the
 * text had when centred in the same line box.
 */
function AlloyWordmark() {
  return (
    <svg
      viewBox="0 -1090 2435 1410"
      role="img"
      aria-label={"alloy"}
      class="block h-[1.41em] w-[2.435em]"
      fill="currentColor"
    >
      <path d="M279 9.9Q220 9.9 171.5 -9.6Q122.9 -29 88 -65.8Q53.1 -102.6 34.2 -154Q15.3 -205.5 15.3 -269.3Q15.3 -355.3 48.3 -418Q81.3 -480.7 140.9 -514.5Q200.6 -548.3 278.8 -548.3Q329.4 -548.3 367 -537.4Q404.6 -526.6 431.2 -507.4Q457.9 -488.3 473.3 -462.3H480.4L485.9 -540.1H670.9V0H476.1V-77.7H469.1Q443.9 -37.1 392.6 -13.6Q341.4 9.9 279 9.9ZM340.4 -136.4Q382.4 -136.4 412.9 -152.8Q443.4 -169.2 459.3 -197.4Q475.3 -225.6 475.3 -260.6V-279.4Q475.3 -315 459.3 -342.5Q443.4 -370 412.9 -386Q382.4 -402 340.4 -402Q302.1 -402 273.2 -386.9Q244.3 -371.9 227.6 -342.1Q211 -312.4 211 -269.3Q211 -226.7 227.1 -196.9Q243.1 -167 272.2 -151.7Q301.2 -136.4 340.4 -136.4ZM728.3 0V-729H923V0ZM980.3 0V-729H1175V0ZM1529.1 10Q1454.9 10 1394.2 -8.6Q1333.6 -27.1 1290 -63.1Q1246.4 -99 1222.9 -151Q1199.4 -203 1199.4 -269.9Q1199.4 -358.6 1240.6 -421.1Q1281.7 -483.7 1355.6 -516.8Q1429.6 -549.9 1529.1 -549.9Q1603.4 -549.9 1664.1 -531.3Q1724.7 -512.7 1768.3 -476.8Q1811.9 -440.9 1835.4 -388.8Q1858.9 -336.7 1858.9 -269.9Q1858.9 -182.3 1818.1 -119.2Q1777.4 -56.1 1703.6 -23.1Q1629.7 10 1529.1 10ZM1529.1 -138.1Q1573.3 -138.1 1603.5 -154.2Q1633.7 -170.3 1649.3 -200.1Q1664.9 -229.9 1664.9 -269.9Q1664.9 -300.6 1655.9 -325.1Q1647 -349.7 1629.9 -366.9Q1612.9 -384.1 1587.4 -393.4Q1562 -402.6 1529.1 -402.6Q1485.9 -402.6 1455.6 -386.5Q1425.4 -370.4 1409.9 -340.6Q1394.3 -310.9 1394.3 -269.9Q1394.3 -239.3 1403.2 -215.1Q1412.1 -191 1429.2 -173.8Q1446.3 -156.6 1471.3 -147.4Q1496.3 -138.1 1529.1 -138.1ZM1867.7 167V14.7H1941.4Q1973.6 14.7 1993.6 9.4Q2013.7 4.1 2026.1 -6.4Q2038.6 -16.9 2045.7 -32.1L2057.6 -55.9V-34.1L1806 -540.1H2014.9L2105.6 -314.3L2143.3 -214.3H2151.9L2187.7 -314.3L2274.7 -540.1H2476.6L2213.1 23Q2188.4 76.9 2153.8 108.2Q2119.1 139.6 2072.8 153.3Q2026.4 167 1964.1 167Z" />
    </svg>
  )
}

export { AlloyLogo }
