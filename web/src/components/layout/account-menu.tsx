import { useNavigate } from "@solidjs/router"
import { Show } from "solid-js"

import { StorageQuota } from "@/components/storage-quota"
import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { reportAuthFlowFailure, signOut } from "@/lib/auth-flow"
import { useOpenSettings } from "@/lib/use-open-settings"
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/ui/components/dropdown-menu"
import { LogOutIcon, SettingsIcon, UserIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

function useSignOut() {
  const navigate = useNavigate()

  return async function onSignOut() {
    try {
      await signOut(() => navigate("/login", { replace: true }))
    } catch (cause) {
      toast.error(
        reportAuthFlowFailure("sign-out", t("Couldn't sign out"), cause),
      )
    }
  }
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
        <StorageQuota compact />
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
      <StorageQuota compact class="px-3 py-2" />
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
