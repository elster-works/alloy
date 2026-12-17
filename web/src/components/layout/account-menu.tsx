import { Errored, lazy, Loading, Show } from "solid-js"

import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { useSignOut } from "@/lib/auth-flow"
import { useOpenSettings } from "@/lib/use-open-settings"
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/ui/components/dropdown-menu"
import { LogOutIcon, SettingsIcon, UserIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

// Loads with the menu that shows it; signed-out visitors never need it.
const StorageQuota = lazy(() => import("@/components/storage-quota"), {
  export: "StorageQuota",
})

/**
 * The compact storage meter. Until its code arrives, and if it never does,
 * it shows what the meter shows before the usage read answers, the label
 * over an empty bar, at the same height.
 */
function AccountStorageQuota(props: { class?: string }) {
  const empty = () => (
    <div class={cn("flex flex-col gap-1.5", props.class)}>
      <span class="text-foreground-muted text-xs font-medium max-md:text-sm">
        {t("Storage")}
      </span>
      <div class="h-[3px] w-full rounded-full bg-neutral-200" />
    </div>
  )
  return (
    <Errored fallback={empty()}>
      <Loading fallback={empty()}>
        <StorageQuota compact class={props.class} />
      </Loading>
    </Errored>
  )
}

export function AccountMenuItems(props: { handle: string | null }) {
  const openSettings = useOpenSettings()
  const onSignOut = useSignOut()

  return (
    <>
      <Show when={props.handle}>
        {(handle) => (
          <DropdownMenuItem
            render={(itemProps) => (
              <a {...itemProps} href={userProfileHref(handle())} />
            )}
          >
            <UserIcon />
            {t("Profile")}
          </DropdownMenuItem>
        )}
      </Show>
      <DropdownMenuItem onSelect={() => openSettings()}>
        <SettingsIcon />
        {t("Settings")}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <div class="px-3 py-2">
        <AccountStorageQuota />
      </div>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        variant="destructive"
        onSelect={() => {
          void onSignOut()
        }}
      >
        <LogOutIcon />
        {t("Sign out")}
      </DropdownMenuItem>
    </>
  )
}

/** The phone's account sheet: the same entries as full-width touch rows. */
export function AccountSheetItems(props: {
  handle: string | null
  onClose: () => void
}) {
  const openSettings = useOpenSettings()
  const onSignOut = useSignOut()

  return (
    <>
      <Show when={props.handle}>
        {(handle) => (
          <a
            href={userProfileHref(handle())}
            class={sheetRowClass}
            onClick={() => props.onClose()}
          >
            <UserIcon />
            {t("Profile")}
          </a>
        )}
      </Show>
      <button
        type="button"
        class={sheetRowClass}
        onClick={() => {
          props.onClose()
          openSettings()
        }}
      >
        <SettingsIcon />
        {t("Settings")}
      </button>
      <div class="border-border my-2 border-t" />
      <AccountStorageQuota class="px-3 py-2" />
      <div class="border-border my-2 border-t" />
      <button
        type="button"
        class={cn(sheetRowClass, "text-danger [&>svg]:text-danger")}
        onClick={() => {
          props.onClose()
          void onSignOut()
        }}
      >
        <LogOutIcon />
        {t("Sign out")}
      </button>
    </>
  )
}

const sheetRowClass = cn(
  "flex min-h-12 w-full items-center gap-3 rounded-lg px-3 text-left text-md font-medium outline-none",
  "hover:bg-surface-raised focus-visible:ring-2 focus-visible:ring-ring",
  "[&>svg]:size-5 [&>svg]:shrink-0 [&>svg]:text-foreground-dim",
)
