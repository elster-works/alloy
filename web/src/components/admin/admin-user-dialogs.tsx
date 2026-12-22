import { createMemo, For, Show } from "solid-js"

import type {
  AdminPermissionGroup,
  AdminUser,
  StorageQuotaMode,
  StorageQuotaRule,
  StorageQuotaRuleInput,
  UpdateAdminUserRequest,
} from "@/api/schema.gen"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { createForm } from "@/lib/form"
import {
  ALL_PERMISSIONS,
  coversAllPermissions,
  permissionLabel,
} from "@/lib/permissions"
import { currentUser } from "@/lib/session"
import {
  formatBytes,
  formatQuotaGiB,
  parseRequiredQuotaGiB,
} from "@/lib/storage-format"
import { Badge } from "@/ui/components/badge"
import { Callout } from "@/ui/components/callout"
import { Field, FieldError, FieldTitle } from "@/ui/components/field"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/ui/components/responsive-dialog"
import { useDialogSession } from "@/ui/hooks/use-dialog-session"
import { SaveIcon } from "@/ui/icons"

import { AdminDialogFooter } from "./admin-dialog-footer"
import { QuotaRuleField } from "./quota-rule-field"

type QuotaDraft = {
  mode: StorageQuotaMode
  gib: string
}

type EditUserValues = {
  quota: QuotaDraft
  groupIds: string[]
}

function sameIDs(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false
  const sortedA = [...a].sort()
  const sortedB = [...b].sort()
  return sortedA.every((id, index) => id === sortedB[index])
}

function storedGroupIDs(user: AdminUser): string[] {
  return user.groups.map((g) => g.id)
}

function sameQuotaRule(a: StorageQuotaRule, b: StorageQuotaRuleInput): boolean {
  return a.mode === b.mode && (a.bytes ?? null) === (b.bytes ?? null)
}

function quotaRuleFromDraft(draft: QuotaDraft): StorageQuotaRuleInput {
  if (draft.mode === "limit") {
    return { mode: "limit", bytes: parseRequiredQuotaGiB(draft.gib) }
  }
  return { mode: draft.mode, bytes: null }
}

function quotaError(draft: QuotaDraft): string | undefined {
  if (draft.mode !== "limit") return undefined
  try {
    parseRequiredQuotaGiB(draft.gib)
    return undefined
  } catch (cause) {
    return errorMessage(cause, t("Invalid quota"))
  }
}

function userChanges(user: AdminUser, values: EditUserValues) {
  const changes: UpdateAdminUserRequest = {}
  const storageQuotaOverride = quotaRuleFromDraft(values.quota)
  if (!sameIDs(values.groupIds, storedGroupIDs(user)))
    changes.groupIds = values.groupIds
  if (!sameQuotaRule(user.storageQuotaOverride, storageQuotaOverride))
    changes.storageQuotaOverride = storageQuotaOverride
  return Object.keys(changes).length ? changes : null
}

/** What a group grants, in a line short enough to sit under its name. */
function groupSummary(group: AdminPermissionGroup): string {
  if (group.permissions.length === 0) return t("No permissions")
  if (coversAllPermissions(group.permissions, ALL_PERMISSIONS))
    return t("All permissions")
  return group.permissions.map(permissionLabel).join(", ")
}

type UserEditorProps = {
  user: AdminUser
  groups: readonly AdminPermissionGroup[]
  /** The signed-in admin is editing their own account. */
  self: boolean
  busy: boolean
  onUpdate: (changes: UpdateAdminUserRequest) => Promise<void>
}

export function EditUserDialog(
  props: UserEditorProps & {
    open: boolean
    onOpenChange: (open: boolean) => void
  },
) {
  const stored = createMemo(
    () => ({
      groupIds: storedGroupIDs(props.user),
      quota: {
        mode: props.user.storageQuotaOverride.mode,
        gib:
          props.user.storageQuotaOverride.mode === "limit"
            ? formatQuotaGiB(props.user.storageQuotaOverride.bytes)
            : "",
      },
    }),
    {
      equals: (a, b) =>
        sameIDs(a.groupIds, b.groupIds) &&
        a.quota.mode === b.quota.mode &&
        a.quota.gib === b.quota.gib,
    },
  )

  const session = useDialogSession(
    () => props.open,
    () => props.onOpenChange(false),
  )

  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <ResponsiveDialogContent variant="secondary">
        {/* Saved changes reseed the draft; closing discards it. */}
        <Show when={session()} keyed>
          {(opening) => (
            <Show when={stored()} keyed>
              {(initial) => (
                <EditUserForm
                  initial={initial}
                  user={props.user}
                  groups={props.groups}
                  self={props.self}
                  busy={props.busy}
                  onClose={opening.close}
                  onUpdate={props.onUpdate}
                />
              )}
            </Show>
          )}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

function EditUserForm(
  props: UserEditorProps & {
    initial: EditUserValues
    onClose: () => void
  },
) {
  const actorPerms = () => currentUser()?.permissions ?? []
  const form = createForm<EditUserValues>({
    defaultValues: props.initial,
    validators: { quota: { onSubmit: quotaError } },
    onSubmit: async (values) => {
      if (props.busy) return
      const changes = userChanges(props.user, values)
      if (changes) await props.onUpdate(changes)
      props.onClose()
    },
  })
  // An invalid quota keeps Save enabled so submitting can say what is wrong.
  const dirty = createMemo(
    () =>
      quotaError(form.values.quota) !== undefined ||
      userChanges(props.user, form.values) !== null,
  )
  const submitError = () => {
    const invalidQuota = form.errors("quota")[0]
    if (invalidQuota) return invalidQuota
    const cause = form.submitError()
    return cause ? errorMessage(cause, t("Couldn't update user")) : null
  }

  // Saving this would take user management away from the admin doing it,
  // and nobody but another admin could give it back.
  const losesOwnAccess = () =>
    props.self &&
    !props.groups.some(
      (group) =>
        form.values.groupIds.includes(group.id) &&
        group.permissions.includes("users:manage"),
    )

  function toggleGroup(groupId: string, checked: boolean) {
    const current = form.values.groupIds
    const next = checked
      ? current.includes(groupId)
        ? current
        : [...current, groupId]
      : current.filter((id) => id !== groupId)
    form.setValue("groupIds", next)
  }

  return (
    <form onSubmit={form.handleSubmit}>
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>{t("Edit user")}</ResponsiveDialogTitle>
        <ResponsiveDialogDescription>
          {t("Update permission groups and storage quota for {username}.", {
            username: props.user.username,
          })}
        </ResponsiveDialogDescription>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-4 md:my-3 md:max-h-[70vh] md:overflow-y-auto md:py-1">
        <Field aria-labelledby={`groups-${props.user.id}-title`}>
          <FieldTitle id={`groups-${props.user.id}-title`}>
            {t("Permission groups")}
          </FieldTitle>
          <div class="border-border bg-surface divide-border divide-y overflow-hidden rounded-lg border">
            <For each={props.groups}>
              {(group) => {
                const checked = () => form.values.groupIds.includes(group.id)
                const allowed = () =>
                  coversAllPermissions(actorPerms(), group.permissions)
                return (
                  <label
                    class={
                      allowed()
                        ? "hover:bg-surface-hover flex cursor-pointer items-start gap-3 px-3 py-2.5 transition-colors"
                        : "flex items-start gap-3 px-3 py-2.5 opacity-55"
                    }
                  >
                    <input
                      type="checkbox"
                      checked={checked()}
                      disabled={props.busy || !allowed()}
                      onChange={(event) =>
                        toggleGroup(group.id, event.currentTarget.checked)
                      }
                      class="accent-accent mt-0.5 size-4 shrink-0 rounded"
                    />
                    <span class="min-w-0 flex-1">
                      <span class="flex items-center gap-2 text-sm font-medium">
                        <span>{group.name}</span>
                        <Show when={group.isSystem}>
                          <Badge variant="accent">{t("System")}</Badge>
                        </Show>
                      </span>
                      <span class="text-foreground-muted block text-xs leading-relaxed">
                        {allowed()
                          ? groupSummary(group)
                          : t("Grants permissions you don't hold.")}
                      </span>
                    </span>
                  </label>
                )
              }}
            </For>
          </div>
        </Field>
        <Show when={props.user.groupsManaged}>
          <Callout tone="info">
            {t(
              "Single sign-on sets this user's groups each time they sign in, so a change here lasts until their next sign-in.",
            )}
          </Callout>
        </Show>
        <Show when={losesOwnAccess()}>
          <Callout tone="warning">
            {t(
              "This removes your own access to user management. You won't be able to undo it yourself.",
            )}
          </Callout>
        </Show>
        <FieldError>{submitError()}</FieldError>
        <QuotaRuleField
          id={`quota-${props.user.id}`}
          label={t("Storage quota override")}
          inheritLabel={t("Inherit from groups")}
          description={t("Current effective quota: {quota}.", {
            quota:
              props.user.storageQuotaBytes === null
                ? t("Unlimited")
                : formatBytes(props.user.storageQuotaBytes),
          })}
          mode={form.values.quota.mode}
          quotaGiB={form.values.quota.gib}
          disabled={props.busy}
          onModeChange={(mode) =>
            form.setValue("quota", { ...form.values.quota, mode })
          }
          onQuotaGiBChange={(gib) =>
            form.setValue("quota", { ...form.values.quota, gib })
          }
        />
        <Show when={props.user.quotaManaged}>
          <Callout tone="info">
            {t(
              "Single sign-on sets this user's storage quota override each time they sign in, so a change here lasts until their next sign-in.",
            )}
          </Callout>
        </Show>
      </ResponsiveDialogBody>
      <AdminDialogFooter
        pending={props.busy}
        failed={Boolean(submitError())}
        disabled={!dirty()}
        pendingLabel={t("Saving…")}
      >
        <SaveIcon />
        {t("Save")}
      </AdminDialogFooter>
    </form>
  )
}
