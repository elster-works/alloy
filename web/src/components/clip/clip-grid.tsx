import type { ComponentProps } from "@solidjs/web"
import { omit } from "solid-js"

import { cn } from "@/ui/lib/utils"

/** Every clip and screenshot list: one card, in rows of 16:9 frames. */
export function ClipGrid(props: ComponentProps<"div">) {
  const rest = omit(props, "class")
  return (
    <div
      data-slot="clip-grid"
      class={cn(
        // Columns floor at 360px, four across a 1920px window, and stretch
        // with `1fr` to fill the row, so there's no dead right gutter.
        "grid grid-cols-1 gap-x-4 gap-y-7 md:[grid-template-columns:repeat(auto-fill,minmax(min(360px,100%),1fr))]",
        // Offscreen cards skip layout and paint. `auto` keeps a card's last
        // rendered size once it has been on screen, so scrolling back up
        // doesn't resize rows; 300px stands in for cards not yet shown.
        // content-visibility inside a scroll container has known iOS WebKit
        // scroll-geometry bugs (wrong scrollHeight, unscrollable regions), so
        // the render-skipping optimization is desktop-only.
        "md:[&>*]:[contain-intrinsic-size:auto_300px] md:[&>*]:[content-visibility:auto]",
        props.class,
      )}
      {...rest}
    />
  )
}
