import { query, revalidate } from "@solidjs/router"
import { createMemo, createSignal, Errored, For, Loading, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminPermissionGroup,
  CreateAdminPermissionGroupRequest,
  Permission,
  StorageQuotaMode,
  StorageQuotaRuleInput,
  UpdateAdminPermissionGroupRequest,
} from "@/api/schema.gen"
import { LimitedInput } from "@/components/form/limited-field"
import {
  PermissionBadges,
  PermissionChecklist,
} from "@/components/permission-checklist"
import { t, tp } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { errorMessage } from "@/lib/error-message"
import { ALL_PERMISSIONS, coversAllPermissions } from "@/lib/permissions"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import {
  formatQuotaGiB,
  formatQuotaRuleLabel,
  parseRequiredQuotaGiB,
} from "@/lib/storage-format"
import { invalidateStorageUsage } from "@/lib/user-queries"
import { Badge } from "@/ui/components/badge"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import {
  Field,
  FieldDescription,
  FieldLabel,
  FieldTitle,
} from "@/ui/components/field"
import { LoadingState } from "@/ui/components/loading-state"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/ui/components/responsive-dialog"
import { Switch } from "@/ui/components/switch"
import { useDialogSession } from "@/ui/hooks/use-dialog-session"
import { MoreVerticalIcon, PencilIcon, PlusIcon, Trash2Icon } from "@/ui/icons"

import { adminLoadError } from "./admin-load-error"
import { QuotaRuleField } from "./quota-rule-field"

export const getAdminGroups = query(
  async () => (await api.listAdminGroups()).items,
  "adminGroups",
)

export function AdminGroupsCard() {
  return (
    <Errored fallback={adminLoadError(t("Failed to load permission groups"))}>
      <Loading fallback={<LoadingState variant="panel" />}>
        <AdminGroupsContent />
      </Loading>
    </Errored>
  )
}

function AdminGroupsContent() {
  const groups = createMemo(() => getAdminGroups())
  const [createOpen, setCreateOpen] = createSignal(false)
  const [editing, setEditing] = createSignal<AdminPermissionGroup | null>(null)
  const [deleting, setDeleting] = createSignal<AdminPermissionGroup | null>(
    null,
  )

  return (
    <div class="flex flex-col gap-4">
      <div class="flex items-center justify-between gap-3">
        <p class="text-foreground-muted text-sm">
          {groups().length}{" "}
          {tp(groups().length, "permission group", "permission groups")}
        </p>
        <Button type="button" onClick={() => setCreateOpen(true)}>
          <PlusIcon />
          {t("Create group")}
        </Button>
      </div>

      <div class="border-border bg-surface divide-border flex flex-col divide-y overflow-hidden rounded-xl border">
        <For each={groups()} keyed={(group) => group.id}>
          {(group) => (
            <div class="flex items-start gap-3 px-4 py-4">
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-base font-semibold">{group().name}</span>
                  <code class="text-foreground-dim font-mono text-xs">
                    {group().slug}
                  </code>
                  <Show when={group().isSystem}>
                    <Badge variant="accent">{t("System")}</Badge>
                  </Show>
                  <Show when={group().isDefault}>
                    <Badge>{t("Default")}</Badge>
                  </Show>
                  <Show when={group().oidcClaimValue}>
                    {(claim) => (
                      <Badge>{t("OIDC: {claim}", { claim: claim() })}</Badge>
                    )}
                  </Show>
                  <Show when={formatQuotaRuleLabel(group().storageQuota)}>
                    {(quota) => (
                      <Badge>{t("Quota: {quota}", { quota: quota() })}</Badge>
                    )}
                  </Show>
                </div>
                <p class="text-foreground-dim mt-1 text-xs">
                  {group().memberCount}{" "}
                  {tp(group().memberCount, "member", "members")}
                </p>
                <Show
                  when={group().permissions.length > 0}
                  fallback={
                    <p class="text-foreground-dim mt-2 text-xs">
                      {t("No permissions")}
                    </p>
                  }
                >
                  <PermissionBadges
                    class="mt-2"
                    permissions={group().permissions}
                  />
                </Show>
              </div>
              <DropdownMenu>
                <DropdownMenuTrigger
                  // The server refuses changes to a group that grants more
                  // than the caller holds.
                  disabled={!withinOwnPermissions(group().permissions)}
                  render={(triggerProps) => (
                    <Button
                      {...triggerProps}
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t("Group actions")}
                      title={
                        withinOwnPermissions(group().permissions)
                          ? undefined
                          : t(
                              "This group grants permissions you don't hold, so you can't change it.",
                            )
                      }
                    >
                      <MoreVerticalIcon class="size-3.5" />
                    </Button>
                  )}
                />
                <DropdownMenuContent align="end" sideOffset={6}>
                  <DropdownMenuItem onSelect={() => setEditing(group())}>
                    <PencilIcon /> {t("Edit group")}
                  </DropdownMenuItem>
                  <Show when={!group().isSystem}>
                    <DropdownMenuItem
                      variant="destructive"
                      onSelect={() => setDeleting(group())}
                    >
                      <Trash2Icon /> {t("Delete group")}
                    </DropdownMenuItem>
                  </Show>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          )}
        </For>
      </div>

      <GroupEditorDialog
        open={createOpen()}
        group={null}
        onOpenChange={setCreateOpen}
        onSaved={() => revalidate(getAdminGroups.key)}
      />
      <Show when={editing()} keyed>
        {(group) => (
          <GroupEditorDialog
            open={true}
            group={group}
            onOpenChange={(next) => {
              // A save that lands late closes its own group's editor only.
              if (!next)
                setEditing((current) => (current === group ? null : current))
            }}
            onSaved={() => {
              revalidate(getAdminGroups.key)
              invalidateStorageUsage()
            }}
          />
        )}
      </Show>
      <ConfirmDeleteDialog
        open={deleting() !== null}
        onOpenChange={(next) => {
          if (!next) setDeleting(null)
        }}
        title={t("Delete {name}?", { name: deleting()?.name ?? "" })}
        description={t(
          "Members will lose any permissions granted only by this group.",
        )}
        confirmLabel={t("Delete")}
        pendingLabel={t("Deleting…")}
        fallbackError={t("Couldn't delete permission group")}
        onConfirm={async () => {
          const target = deleting()
          if (!target) return
          await api.deleteAdminGroup({ path: { groupId: target.id } })
        }}
        onSettled={() => {
          setDeleting(null)
          revalidate(getAdminGroups.key)
          invalidateStorageUsage()
        }}
      />
    </div>
  )
}

function withinOwnPermissions(permissions: readonly Permission[]): boolean {
  return coversAllPermissions(currentUser()?.permissions, permissions)
}

/** A default group may not make every new account a manager. */
function canBeDefault(permissions: readonly Permission[]): boolean {
  return (
    !permissions.includes("users:manage") &&
    !permissions.includes("instance:manage")
  )
}

interface GroupEditorProps {
  /** The group to edit, or null to create one. */
  group: AdminPermissionGroup | null
  onSaved: () => void
}

function GroupEditorDialog(
  props: GroupEditorProps & {
    open: boolean
    onOpenChange: (open: boolean) => void
  },
) {
  const session = useDialogSession(
    () => props.open,
    () => props.onOpenChange(false),
  )
  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <ResponsiveDialogContent variant="secondary">
        <Show when={session()} keyed>
          {(opening) => (
            <GroupEditorForm
              group={props.group}
              onSaved={() => props.onSaved()}
              onClose={opening.close}
            />
          )}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

function GroupEditorForm(props: GroupEditorProps & { onClose: () => void }) {
  const isEdit = () => props.group !== null
  const isSystem = () => props.group?.isSystem === true
  const [slug, setSlug] = createSignal(props.group?.slug ?? "")
  const [name, setName] = createSignal(props.group?.name ?? "")
  const [isDefault, setIsDefault] = createSignal(
    props.group?.isDefault ?? false,
  )
  const [oidcClaim, setOidcClaim] = createSignal(
    props.group?.oidcClaimValue ?? "",
  )
  const [quotaMode, setQuotaMode] = createSignal<StorageQuotaMode>(
    props.group?.storageQuota.mode ?? "inherit",
  )
  const [quotaGiB, setQuotaGiB] = createSignal(
    props.group?.storageQuota.mode === "limit"
      ? formatQuotaGiB(props.group.storageQuota.bytes)
      : "",
  )
  const [permissions, setPermissions] = createSignal<Permission[]>(
    props.group ? [...props.group.permissions] : ["clips:read"],
  )
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)

  // The claim mapping only means something while single sign-on is on.
  const oidcEnabled = () => publicConfig().oidc !== null

  function lockedReason(perm: Permission): string | undefined {
    if (isSystem() && (perm === "instance:manage" || perm === "users:manage"))
      return t("The Admin group always keeps this permission.")
    if (!hasPermission(perm))
      return t("You can't grant a permission you don't hold.")
    return undefined
  }

  function togglePerm(perm: Permission, checked: boolean) {
    const next = checked
      ? [...permissions().filter((p) => p !== perm), perm]
      : permissions().filter((p) => p !== perm)
    setPermissions(next)
    if (!canBeDefault(next)) setIsDefault(false)
  }

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (busy()) return
    setBusy(true)
    setError(null)
    try {
      const claim = oidcClaim().trim()
      const storageQuota: StorageQuotaRuleInput =
        quotaMode() === "limit"
          ? { mode: "limit", bytes: parseRequiredQuotaGiB(quotaGiB()) }
          : { mode: quotaMode(), bytes: null }
      if (props.group) {
        const body: UpdateAdminPermissionGroupRequest = {
          name: name().trim(),
          permissions: permissions(),
          isDefault: isDefault(),
          storageQuota,
        }
        // A hidden field keeps whatever mapping the group already has.
        if (oidcEnabled()) body.oidcClaimValue = claim ? claim : null
        await api.updateAdminGroup({ path: { groupId: props.group.id }, body })
      } else {
        const body: CreateAdminPermissionGroupRequest = {
          slug: slug().trim().toLowerCase(),
          name: name().trim(),
          permissions: permissions(),
          isDefault: isDefault(),
          storageQuota,
        }
        if (claim) body.oidcClaimValue = claim
        await api.createAdminGroup({ body })
      }
      props.onSaved()
      props.onClose()
    } catch (cause) {
      setError(errorMessage(cause, t("Couldn't save permission group")))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form onSubmit={(event) => void submit(event)}>
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>
          {isEdit() ? t("Edit permission group") : t("Create permission group")}
        </ResponsiveDialogTitle>
        <ResponsiveDialogDescription>
          {props.group && props.group.memberCount > 0
            ? tp(
                props.group.memberCount,
                "Changes apply to {count} member right away.",
                "Changes apply to {count} members right away.",
              )
            : t("Members hold every permission checked here.")}
        </ResponsiveDialogDescription>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-4 md:my-3 md:max-h-[70vh] md:overflow-y-auto md:py-1">
        <Field>
          <FieldLabel for="group-name">{t("Name")}</FieldLabel>
          <LimitedInput
            id="group-name"
            value={name()}
            onInput={(event) => setName(event.currentTarget.value)}
            maxCharacters={64}
            disabled={busy()}
            required
          />
        </Field>
        <Show when={!isEdit()}>
          <Field>
            <FieldLabel for="group-slug">{t("Slug")}</FieldLabel>
            <LimitedInput
              id="group-slug"
              value={slug()}
              onInput={(event) => setSlug(event.currentTarget.value)}
              placeholder={t("e.g. game-curators")}
              maxCharacters={64}
              disabled={busy()}
              required
            />
            <FieldDescription>
              {t(
                "Lowercase letters, digits, dashes and underscores. It can't be changed later.",
              )}
            </FieldDescription>
          </Field>
        </Show>
        <Show when={oidcEnabled()}>
          <Field>
            <FieldLabel for="group-oidc-claim">
              {t("Single sign-on group")}
            </FieldLabel>
            <LimitedInput
              id="group-oidc-claim"
              value={oidcClaim()}
              onInput={(event) => setOidcClaim(event.currentTarget.value)}
              maxCharacters={128}
              disabled={busy()}
            />
            <FieldDescription>
              {t(
                "The value in the provider's groups claim that puts someone in this group. Leave empty to match the slug.",
              )}
            </FieldDescription>
          </Field>
        </Show>
        <QuotaRuleField
          id="group-quota"
          label={t("Storage quota")}
          inheritLabel={t("Inherit default")}
          description={t(
            "When a user belongs to multiple groups, the most generous quota applies.",
          )}
          mode={quotaMode()}
          quotaGiB={quotaGiB()}
          disabled={busy()}
          onModeChange={setQuotaMode}
          onQuotaGiBChange={setQuotaGiB}
        />
        <Field aria-labelledby="group-permissions-title">
          <FieldTitle id="group-permissions-title">
            {t("Permissions")}
          </FieldTitle>
          <PermissionChecklist
            permissions={ALL_PERMISSIONS}
            selected={permissions()}
            onToggle={togglePerm}
            disabled={busy()}
            locked={lockedReason}
          />
        </Field>
        <div class="flex items-center justify-between gap-3">
          <div>
            <label for="group-default" class="text-sm font-medium">
              {t("Default for new users")}
            </label>
            <p
              id="group-default-hint"
              class="text-foreground-muted mt-0.5 text-xs leading-relaxed"
            >
              {canBeDefault(permissions())
                ? t("New accounts join every default group.")
                : t(
                    "A group that manages users or the instance can't be a default.",
                  )}
            </p>
          </div>
          <Switch
            id="group-default"
            aria-describedby="group-default-hint"
            checked={isDefault()}
            onCheckedChange={setIsDefault}
            disabled={busy() || !canBeDefault(permissions())}
          />
        </div>
      </ResponsiveDialogBody>
      {/* Outside the scrolling body, so it can't sit below the fold. */}
      <Show when={error()}>
        {(msg) => (
          <div class="px-4 pb-3 md:px-6">
            <Callout tone="destructive">{msg()}</Callout>
          </div>
        )}
      </Show>
      <ResponsiveDialogFooter>
        <Button
          type="button"
          variant="ghost"
          onClick={() => props.onClose()}
          disabled={busy()}
        >
          {t("Cancel")}
        </Button>
        <Button type="submit" disabled={busy() || !name().trim()}>
          {busy() ? t("Saving…") : t("Save")}
        </Button>
      </ResponsiveDialogFooter>
    </form>
  )
}
