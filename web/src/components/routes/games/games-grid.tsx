import type { JSX } from "@solidjs/web"

import { cn } from "@/ui/lib/utils"

type GamesGridProps = {
  children: JSX.Element
}

export function GamesGrid(props: GamesGridProps) {
  return (
    <div
      class={cn(
        // The clip grid's columns, so game banners and clip thumbnails line
        // up the same way on every page.
        "grid gap-x-4 gap-y-7",
        "[grid-template-columns:repeat(auto-fill,minmax(min(360px,100%),1fr))]",
      )}
    >
      {props.children}
    </div>
  )
}
