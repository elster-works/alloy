import { createMemo, Show } from "solid-js"

import type {
  AdminUser,
  UpdateAdminUserRequest,
  UserRole,
} from "@/api/schema.gen"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { createForm } from "@/lib/form"
import { formatQuotaGiB, parseQuotaGiB } from "@/lib/storage-format"
import { Field, FieldError, FieldLabel } from "@/ui/components/field"
import { Input } from "@/ui/components/input"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/ui/components/responsive-dialog"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { SaveIcon } from "@/ui/icons"

import { AdminDialogFooter } from "./admin-dialog-footer"

type EditUserValues = {
  quotaGiB: string
  role: UserRole
}

function storedRole(user: AdminUser): UserRole {
  return user.role === "admin" ? "admin" : "user"
}

function quotaError(quotaGiB: string): string | undefined {
  try {
    parseQuotaGiB(quotaGiB)
    return undefined
  } catch (cause) {
    return errorMessage(cause, t("Invalid quota"))
  }
}

function userChanges(user: AdminUser, values: EditUserValues) {
  const changes: UpdateAdminUserRequest = {}
  const storageQuotaBytes = parseQuotaGiB(values.quotaGiB)
  if (values.role !== storedRole(user)) changes.role = values.role
  if (storageQuotaBytes !== user.storageQuotaBytes)
    changes.storageQuotaBytes = storageQuotaBytes
  return Object.keys(changes).length ? changes : null
}

type UserEditorProps = {
  user: AdminUser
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
      role: storedRole(props.user),
      quotaGiB: formatQuotaGiB(props.user.storageQuotaBytes),
    }),
    {
      equals: (a, b) => a.role === b.role && a.quotaGiB === b.quotaGiB,
    },
  )

  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <ResponsiveDialogContent variant="secondary">
        {/* Saved changes reseed the draft; closing discards it. */}
        <Show when={stored()} keyed>
          {(initial) => (
            <EditUserForm
              initial={initial}
              user={props.user}
              busy={props.busy}
              onClose={() => props.onOpenChange(false)}
              onUpdate={props.onUpdate}
            />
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
  const form = createForm<EditUserValues>({
    defaultValues: props.initial,
    validators: { quotaGiB: { onSubmit: quotaError } },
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
      quotaError(form.values.quotaGiB) !== undefined ||
      userChanges(props.user, form.values) !== null,
  )
  const submitError = () => {
    const invalidQuota = form.errors("quotaGiB")[0]
    if (invalidQuota) return invalidQuota
    const cause = form.submitError()
    return cause ? errorMessage(cause, t("Couldn't update user")) : null
  }

  return (
    <form onSubmit={form.handleSubmit}>
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>{t("Edit user")}</ResponsiveDialogTitle>
        <ResponsiveDialogDescription>
          {t("Update role and storage quota for {username}.", {
            username: props.user.username,
          })}
        </ResponsiveDialogDescription>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-4">
        <Field>
          <FieldLabel for={`role-${props.user.id}`}>{t("Role")}</FieldLabel>
          <Select
            value={form.values.role}
            onValueChange={(next) => {
              if (next === "admin" || next === "user")
                form.setValue("role", next)
            }}
            disabled={props.busy}
          >
            <SelectTrigger id={`role-${props.user.id}`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="user">{t("User")}</SelectItem>
              <SelectItem value="admin">{t("Admin")}</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <FieldError>{submitError()}</FieldError>
        <Field>
          <FieldLabel for={`quota-${props.user.id}`}>
            {t("Storage quota (GiB)")}
          </FieldLabel>
          <Input
            id={`quota-${props.user.id}`}
            type="number"
            min={1}
            step={1}
            value={form.values.quotaGiB}
            placeholder={t("Unlimited")}
            disabled={props.busy}
            onInput={(event) =>
              form.setValue("quotaGiB", event.currentTarget.value)
            }
          />
        </Field>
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
