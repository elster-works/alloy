import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import {
  mobileDrawerContentClass,
  MobileDrawerHandle,
} from "@/components/app/mobile-drawer-surface"
import type { UserChipData } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import {
  Drawer,
  DrawerContent,
  DrawerTitle,
  DrawerTrigger,
} from "@/ui/components/drawer"

import { AccountSheetItems } from "./account-menu"

export default function MobileUserDrawer(props: {
  chip: UserChipData
  handle: string
  secondaryLabel: string | null
  triggerLabel: string
  triggerClass: string
  triggerContent: JSX.Element
}) {
  const [sheetOpen, setSheetOpen] = createSignal(false)

  return (
    <Drawer open={sheetOpen()} onOpenChange={setSheetOpen}>
      <DrawerTrigger aria-label={props.triggerLabel} class={props.triggerClass}>
        {props.triggerContent}
      </DrawerTrigger>
      <DrawerContent class={mobileDrawerContentClass}>
        <MobileDrawerHandle />
        <div class="flex items-center gap-3 px-5 pt-3 pb-3">
          <TintedAvatar
            avatar={props.chip.avatar}
            size="lg"
            class="!size-10 shrink-0"
          />
          <div class="flex min-w-0 flex-col">
            <DrawerTitle class="truncate text-base">
              {props.chip.name}
            </DrawerTitle>
            <Show when={props.secondaryLabel}>
              {(secondary) => (
                <span class="text-foreground-dim truncate text-sm">
                  @{secondary()}
                </span>
              )}
            </Show>
          </div>
        </div>
        <div class="flex flex-col px-2 pb-[max(1rem,env(safe-area-inset-bottom))]">
          <AccountSheetItems
            handle={props.handle}
            onClose={() => setSheetOpen(false)}
          />
        </div>
      </DrawerContent>
    </Drawer>
  )
}
