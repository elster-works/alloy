import { createMemo, For, Show } from "solid-js"

import type { Permission } from "@/api/schema.gen"
import { t } from "@/i18n"
import {
  ALL_PERMISSIONS,
  isAdminPermission,
  PERMISSION_CATEGORIES,
  permissionDescription,
  permissionLabel,
  permissionMeta,
} from "@/lib/permissions"
import { Badge } from "@/ui/components/badge"
import { cn, type ClassValue } from "@/ui/lib/utils"

/**
 * The one list for choosing permissions: the consent page, API tokens and
 * permission groups all show it. Permissions are grouped by what they reach,
 * with administration set apart, since those reach beyond the user's own
 * account.
 */
export function PermissionChecklist(props: {
  /** The permissions to offer. Shown in catalog order, whatever order this has. */
  permissions: readonly Permission[]
  selected: readonly Permission[]
  onToggle: (permission: Permission, checked: boolean) => void
  disabled?: boolean
  /** Why a permission cannot be changed, or undefined when it can. */
  locked?: (permission: Permission) => string | undefined
  /** Field name, for a list a real form submits. */
  name?: string
  class?: ClassValue
}) {
  const sections = createMemo(() =>
    PERMISSION_CATEGORIES.map((category) => ({
      ...category,
      permissions: ALL_PERMISSIONS.filter(
        (permission) =>
          props.permissions.includes(permission) &&
          permissionMeta(permission).category === category.id,
      ),
    })).filter((section) => section.permissions.length > 0),
  )

  return (
    <div class={cn("flex flex-col gap-4", props.class)}>
      <For each={sections()}>
        {(section) => (
          <fieldset class="border-border bg-surface overflow-hidden rounded-lg border">
            <legend class="sr-only">{t(section.label)}</legend>
            <div class="border-border bg-foreground/5 flex flex-col gap-1 border-b px-3 py-2.5">
              <span
                aria-hidden="true"
                class="text-foreground text-md font-semibold tracking-[var(--tracking-tight)]"
              >
                {t(section.label)}
              </span>
              <Show when={section.id === "admin"}>
                <span class="text-danger text-xs">
                  {t("Reaches other people's content, accounts or the server.")}
                </span>
              </Show>
            </div>
            <div class="divide-border divide-y">
              <For each={section.permissions}>
                {(permission) => {
                  const reason = () => props.locked?.(permission)
                  const blocked = () =>
                    props.disabled === true || reason() !== undefined
                  return (
                    <label
                      class={cn(
                        "flex items-start gap-3 px-3 py-2.5",
                        blocked()
                          ? "cursor-default"
                          : "hover:bg-surface-hover cursor-pointer transition-colors",
                      )}
                    >
                      <input
                        type="checkbox"
                        name={props.name}
                        value={permission}
                        checked={props.selected.includes(permission)}
                        disabled={blocked()}
                        onChange={(event) =>
                          props.onToggle(
                            permission,
                            event.currentTarget.checked,
                          )
                        }
                        class="accent-accent mt-0.5 size-4 shrink-0 rounded"
                      />
                      <span
                        class={cn(
                          "min-w-0 flex-1",
                          reason() !== undefined && "opacity-60",
                        )}
                      >
                        <span class="block text-sm font-medium">
                          {permissionLabel(permission)}
                        </span>
                        <span class="text-foreground-muted block text-xs leading-relaxed">
                          {reason() ?? permissionDescription(permission)}
                        </span>
                      </span>
                    </label>
                  )
                }}
              </For>
            </div>
          </fieldset>
        )}
      </For>
    </div>
  )
}

/**
 * A set of permissions as badges, administration ones marked. With
 * `effective`, a permission outside it is struck through: the holder's
 * account no longer has it, so the token or session cannot use it.
 */
export function PermissionBadges(props: {
  permissions: readonly Permission[]
  effective?: readonly Permission[]
  class?: ClassValue
}) {
  const everything = () =>
    props.effective === undefined &&
    ALL_PERMISSIONS.every((permission) =>
      props.permissions.includes(permission),
    )

  return (
    <div class={cn("flex flex-wrap gap-1", props.class)}>
      <Show
        when={!everything()}
        fallback={<Badge variant="accent">{t("All permissions")}</Badge>}
      >
        <For each={props.permissions}>
          {(permission) => {
            const unusable = () =>
              props.effective !== undefined &&
              !props.effective.includes(permission)
            return (
              <Badge
                variant={isAdminPermission(permission) ? "accent" : "default"}
                class={unusable() ? "line-through opacity-55" : undefined}
                title={
                  unusable()
                    ? t(
                        "Your account no longer holds this permission, so it has no effect.",
                      )
                    : undefined
                }
              >
                {permissionLabel(permission)}
              </Badge>
            )
          }}
        </For>
      </Show>
    </div>
  )
}
