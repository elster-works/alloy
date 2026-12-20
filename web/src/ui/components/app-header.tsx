import type { ComponentProps } from "@solidjs/web"

import { divSlot, styledProps } from "@/ui/lib/styled"

function AppHeader(props: ComponentProps<"header">) {
  return (
    <header
      data-slot="app-header"
      {...styledProps(
        props,
        "relative grid min-w-0 grid-flow-col auto-cols-auto items-center gap-2 px-2 sm:gap-3 sm:px-5 md:gap-4 md:px-[var(--app-content-padding)] xl:gap-6",
        "[grid-template-columns:auto_minmax(0,1fr)]",
        "md:[grid-template-columns:auto_auto_minmax(0,1fr)_auto]",
        "h-[var(--header-h)] border-b border-border bg-background",
      )}
    />
  )
}

const AppHeaderBrand = divSlot(
  "app-header-brand",
  "flex min-w-0 items-center justify-self-start md:min-w-max",
)

const AppHeaderActions = divSlot(
  "app-header-actions",
  "flex items-center justify-self-end gap-1 md:col-start-4",
)

export { AppHeader, AppHeaderActions, AppHeaderBrand }
