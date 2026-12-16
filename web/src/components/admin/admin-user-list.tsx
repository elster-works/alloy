import { createMemo, createSignal, For, Show } from "solid-js"

import type {
  AdminPermissionGroup,
  AdminUser,
  UpdateAdminUserRequest,
} from "@/api/schema.gen"
import { storageMeter } from "@/components/storage-quota"
import { t, tp } from "@/i18n"
import { coversAllPermissions } from "@/lib/permissions"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import { useDialogAction } from "@/lib/use-action-feedback"
import { displayName, userAvatar } from "@/lib/user-display"
import { Badge } from "@/ui/components/badge"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { Progress } from "@/ui/components/progress"
import {
  KeyRoundIcon,
  MoreVerticalIcon,
  PencilIcon,
  Trash2Icon,
  UserCheckIcon,
  UserIcon,
  UserXIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { PasskeyLinkDialog } from "./admin-passkey-link"
import { EditUserDialog } from "./admin-user-dialogs"

type UserDialog = "edit" | "passkey-link" | "status" | "delete"

export function UserCard(props: {
  user: AdminUser
  groups: readonly AdminPermissionGroup[]
  self: boolean
  busy: boolean
  onUpdate: (changes: UpdateAdminUserRequest) => Promise<void>
  onDelete: () => Promise<void>
}) {
  const toggle = useDialogAction()
  const [openDialog, setOpenDialog] = createSignal<UserDialog | null>(null)
  const isBanned = () => props.user.adminSuspendedAt !== null
  const statusLabel = () => (isBanned() ? t("Unban") : t("Ban"))
  const name = () => displayName(props.user)
  const avatar = createMemo(() => userAvatar(props.user))
  const meter = createMemo(() =>
    storageMeter(props.user.storageUsedBytes, props.user.storageQuotaBytes),
  )
  // The server refuses to manage an account that holds more than the caller.
  const manageable = () =>
    coversAllPermissions(currentUser()?.permissions, props.user.permissions)
  const dialogOpenChange = (dialog: UserDialog) => (next: boolean) => {
    setOpenDialog(next ? dialog : null)
    if (!next && dialog === "status") toggle.clearError()
  }

  return (
    <div class="flex items-center gap-3 px-4 py-4">
      <div class="bg-surface-sunken size-11 shrink-0 overflow-hidden rounded-full">
        <Show
          when={avatar().src}
          fallback={
            <div
              aria-hidden="true"
              class="grid size-full place-items-center"
              style={{ background: avatar().bg, color: avatar().fg }}
            >
              <UserIcon class="size-1/2" />
            </div>
          }
        >
          {(src) => (
            <img
              src={src()}
              alt=""
              class="size-full object-cover"
              loading="lazy"
            />
          )}
        </Show>
      </div>
      <div class="grid min-w-0 flex-1 items-center gap-1 @xl/panel:grid-cols-2 @xl/panel:gap-x-5">
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-2">
            <span class="truncate text-base font-semibold" title={name()}>
              {name()}
            </span>
            <For each={props.user.groups}>
              {(group) => (
                <Badge
                  variant={group.slug === "admin" ? "accent" : "default"}
                  class="shrink-0"
                >
                  {group.name}
                </Badge>
              )}
            </For>
            <Show when={props.user.status === "disabled"}>
              <Badge variant="danger" class="shrink-0">
                {isBanned() ? t("Banned") : t("Disabled")}
              </Badge>
            </Show>
          </div>
          <div
            class="text-foreground-muted truncate text-sm"
            title={props.user.username}
          >
            {props.user.username}
          </div>
        </div>
        <div class="min-w-0">
          <div class="text-foreground-dim mt-1 flex items-center justify-between gap-2 text-xs tabular-nums">
            <span class="shrink-0">
              {props.user.clipCount} {tp(props.user.clipCount, "clip", "clips")}
            </span>
            <span class={cn("truncate transition-colors", meter().text)}>
              {meter().label}
            </span>
          </div>
          <Show when={props.user.storageQuotaBytes !== null}>
            <Progress
              class="mt-1.5"
              value={meter().pct}
              indicatorClassName={meter().indicator}
              aria-label={t("Storage")}
            />
          </Show>
        </div>
      </div>
      <div class="shrink-0">
        <DropdownMenu>
          <DropdownMenuTrigger
            disabled={props.busy || !manageable()}
            render={(triggerProps) => (
              <Button
                {...triggerProps}
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("User actions")}
                title={
                  manageable()
                    ? undefined
                    : t(
                        "This user holds permissions you don't, so you can't manage them.",
                      )
                }
              >
                <MoreVerticalIcon class="size-3.5" />
              </Button>
            )}
          />
          <DropdownMenuContent align="end" sideOffset={6}>
            <DropdownMenuItem onSelect={() => setOpenDialog("edit")}>
              <PencilIcon /> {t("Edit user")}
            </DropdownMenuItem>
            <Show when={publicConfig().passkeyEnabled}>
              <DropdownMenuItem onSelect={() => setOpenDialog("passkey-link")}>
                <KeyRoundIcon /> {t("Create passkey link")}
              </DropdownMenuItem>
            </Show>
            {/* Locking yourself out of the instance is never the intent. */}
            <DropdownMenuItem
              disabled={props.self}
              onSelect={() => setOpenDialog("status")}
            >
              {isBanned() ? <UserCheckIcon /> : <UserXIcon />}
              {isBanned() ? t("Unban user") : t("Ban user")}
            </DropdownMenuItem>
            <DropdownMenuItem
              variant="destructive"
              disabled={props.self}
              onSelect={() => setOpenDialog("delete")}
            >
              <Trash2Icon /> {t("Delete user")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        <EditUserDialog
          user={props.user}
          groups={props.groups}
          self={props.self}
          busy={props.busy}
          open={openDialog() === "edit"}
          onOpenChange={dialogOpenChange("edit")}
          onUpdate={props.onUpdate}
        />
        <PasskeyLinkDialog
          user={props.user}
          open={openDialog() === "passkey-link"}
          onOpenChange={dialogOpenChange("passkey-link")}
        />
        <ConfirmActionDialog
          open={openDialog() === "status"}
          onOpenChange={dialogOpenChange("status")}
          title={
            isBanned()
              ? t("Unban {username}?", { username: props.user.username })
              : t("Ban {username}?", { username: props.user.username })
          }
          description={
            isBanned()
              ? t(
                  "They'll be able to sign in and their clips will be visible again.",
                )
              : t(
                  "They won't be able to sign in and their clips will be hidden. Their data is kept and you can unban them later.",
                )
          }
          confirmLabel={statusLabel()}
          pendingLabel={statusLabel()}
          confirmVariant={isBanned() ? "primary" : "destructive"}
          pending={props.busy || toggle.pending()}
          error={toggle.error()}
          onConfirm={() =>
            toggle.submit(async () => {
              await props.onUpdate({
                status: isBanned() ? "active" : "disabled",
              })
              setOpenDialog(null)
            }, t("Couldn't update user"))
          }
        />
        <ConfirmDeleteDialog
          open={openDialog() === "delete"}
          onOpenChange={dialogOpenChange("delete")}
          title={t("Delete {username}?", { username: props.user.username })}
          description={t(
            "This removes their sessions and clips. It can't be undone.",
          )}
          confirmLabel={t("Delete")}
          pendingLabel={t("Deleting…")}
          busy={props.busy}
          fallbackError={t("Couldn't remove user")}
          onConfirm={props.onDelete}
        />
      </div>
    </div>
  )
}
