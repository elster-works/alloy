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
        "md:[grid-template-columns:auto_minmax(0,1fr)_auto]",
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
  "flex items-center justify-self-end gap-1 md:col-start-3",
)

/** The header's round icon buttons, whichever component renders them. */
const HEADER_ICON_BUTTON_CLASS_NAME =
  "text-foreground hover:bg-surface-raised data-open:bg-surface-raised focus-visible:ring-ring focus-visible:ring-offset-background active:text-foreground-dim aria-disabled:text-foreground-faint grid size-9 shrink-0 place-items-center rounded-full border-0 bg-transparent p-0 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-offset-2 aria-disabled:pointer-events-none aria-disabled:opacity-40 [&_svg]:size-5"

export {
  AppHeader,
  AppHeaderActions,
  AppHeaderBrand,
  HEADER_ICON_BUTTON_CLASS_NAME,
}
