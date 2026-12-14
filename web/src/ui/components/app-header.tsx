import type { ComponentProps } from "@solidjs/web"

import { divSlot, styledProps } from "@/ui/lib/styled"

function AppHeader(props: ComponentProps<"header">) {
  return (
    <header
      data-slot="app-header"
      {...styledProps(
        props,
        "relative grid min-w-0 grid-flow-col auto-cols-auto items-center gap-2 px-2 sm:gap-3 sm:px-5 md:gap-0 md:px-0",
        "[grid-template-columns:auto_minmax(0,1fr)]",
        // Desktop: left cluster / centered search / right cluster.
        "md:[grid-template-columns:var(--header-grid)]",
        "h-[var(--header-h)] border-b border-border bg-background",
      )}
    />
  )
}

// Keep the 28px mark centred over the sidebar glyphs.
const AppHeaderBrand = divSlot(
  "app-header-brand",
  "flex min-w-0 items-center justify-self-start md:min-w-max md:pl-5",
)

const AppHeaderActions = divSlot(
  "app-header-actions",
  "flex items-center justify-self-end gap-1 md:col-start-3 md:pr-[var(--app-content-padding)]",
)

export { AppHeader, AppHeaderActions, AppHeaderBrand }
