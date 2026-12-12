import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, For, Show } from "solid-js"

import { api } from "@/api/client"
import type { Passkey } from "@/api/schema.gen"
import { LimitedInput } from "@/components/form/limited-field"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import {
  isAuthAttemptCancellation,
  reportAuthFlowFailure,
} from "@/lib/auth-flow"
import { formatCalendarDate } from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { addPasskeyWithLabel } from "@/lib/passkeys"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/ui/components/alert-dialog"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/ui/components/dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { Field, FieldLabel } from "@/ui/components/field"
import { List, ListItem } from "@/ui/components/list"
import {
  CircleAlertIcon,
  PencilIcon,
  PlusIcon,
  SaveIcon,
  Trash2Icon,
} from "@/ui/icons"

/**
 * Applies a successful passkey write to the shown list. The owner refetches
 * in the background, so a failed refetch can't report the write as failed.
 */
export type ApplyPasskeyWrite = (
  update: (passkeys: Passkey[]) => Passkey[],
) => void

export function PasskeysCard(props: {
  passkeys: Passkey[]
  applyWrite: ApplyPasskeyWrite
}) {
  return (
    <SettingsSubsection
      id="passkeys"
      title={t("Passkeys")}
      hint={t("Sign in without a password using your device or hardware key.")}
      action={<AddPasskeyDialog applyWrite={props.applyWrite} />}
    >
      <Show
        when={props.passkeys.length > 0}
        fallback={
          <p class="text-foreground-dim text-xs">{t("No passkeys yet.")}</p>
        }
      >
        <List>
          <For each={props.passkeys} keyed={(passkey) => passkey.id}>
            {(passkey) => (
              <PasskeyRow passkey={passkey()} applyWrite={props.applyWrite} />
            )}
          </For>
        </List>
      </Show>
    </SettingsSubsection>
  )
}

/** Maps a failed registration to the message the dialog shows. */
function registrationError(cause: unknown, fallback: string): Error {
  reportAuthFlowFailure("passkey registration", fallback, cause)
  return new Error(
    isAuthAttemptCancellation(cause)
      ? t("Auth attempt cancelled.")
      : errorMessage(cause, fallback),
  )
}

function AddPasskeyDialog(props: { applyWrite: ApplyPasskeyWrite }) {
  const [open, setOpen] = createSignal(false)
  // The typed name survives a cancel and clears once a passkey is added.
  const [name, setName] = createSignal("")
  // Lives outside the dialog content, so closing mid-registration still
  // records the new passkey.
  const [pending, setPending] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)

  async function register() {
    if (pending()) return
    setPending(true)
    setError(null)
    try {
      const passkey = await addPasskeyWithLabel({ label: name() }).catch(
        (cause: unknown) => {
          throw registrationError(cause, t("Passkey registration failed"))
        },
      )
      setOpen(false)
      setName("")
      props.applyWrite((current) => [...current, passkey])
    } catch (cause) {
      setError(errorMessage(cause, t("Couldn't register passkey")))
    } finally {
      setPending(false)
    }
  }

  function handleOpenChange(next: boolean) {
    setOpen(next)
    // Clearing an in-flight registration would drop its pending state.
    if (!next && !pending()) setError(null)
  }

  return (
    <PasskeyNameDialog
      mode="add"
      open={open()}
      name={name()}
      error={error()}
      busy={pending()}
      onOpenChange={handleOpenChange}
      onNameChange={setName}
      onSubmit={() => void register()}
      submitAction={
        <FeedbackButton
          type="submit"
          variant="primary"
          size="sm"
          state={pending() ? "pending" : error() ? "error" : "idle"}
          pendingLabel={t("Waiting for authenticator…")}
          errorLabel={t("Try again")}
        >
          {t("Register")}
        </FeedbackButton>
      }
    />
  )
}

/** Shared add/rename dialog chrome and name field. */
function PasskeyNameDialog(props: {
  mode: "add" | "edit"
  passkeyId?: string
  open: boolean
  busy: boolean
  name: string
  error: string | null
  onOpenChange: (open: boolean) => void
  onNameChange: (name: string) => void
  onSubmit: () => void
  submitAction: JSX.Element
}) {
  const isAdd = () => props.mode === "add"
  const fieldId = () =>
    isAdd() ? "passkey-name" : `passkey-name-${props.passkeyId}`

  return (
    <Dialog open={props.open} onOpenChange={(next) => props.onOpenChange(next)}>
      <Show
        when={isAdd()}
        fallback={
          <DialogTrigger
            render={(triggerProps) => (
              <Button
                {...triggerProps}
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("Rename passkey")}
              >
                <PencilIcon class="size-3.5" />
              </Button>
            )}
          />
        }
      >
        <DialogTrigger
          render={(triggerProps) => (
            <Button {...triggerProps} type="button" variant="secondary">
              <PlusIcon />
              {t("Add passkey")}
            </Button>
          )}
        />
      </Show>
      <DialogContent variant="secondary">
        <form
          onSubmit={(event) => {
            event.preventDefault()
            event.stopPropagation()
            props.onSubmit()
          }}
        >
          <DialogHeader>
            <DialogTitle>
              {isAdd() ? t("Add a passkey") : t("Rename passkey")}
            </DialogTitle>
            <DialogDescription>
              {isAdd()
                ? t(
                    "Your browser will prompt you to use Touch ID, Face ID, Windows Hello, or a security key.",
                  )
                : t("Give this passkey a name so you can recognise it later.")}
            </DialogDescription>
          </DialogHeader>
          <DialogBody>
            <Field>
              <FieldLabel for={fieldId()}>
                {isAdd() ? t("Name (optional)") : t("Name")}
              </FieldLabel>
              <LimitedInput
                id={fieldId()}
                type="text"
                value={props.name}
                maxlength={64}
                placeholder={t("e.g. Laptop, YubiKey")}
                onInput={(e) => props.onNameChange(e.currentTarget.value)}
                disabled={props.busy}
              />
            </Field>
            <Show when={props.error}>
              <Callout tone="destructive" class="mt-3 text-xs">
                <CircleAlertIcon />
                <span>{props.error}</span>
              </Callout>
            </Show>
          </DialogBody>
          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={props.busy}
              onClick={() => props.onOpenChange(false)}
            >
              {t("Cancel")}
            </Button>
            {props.submitAction}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function PasskeyRow(props: {
  passkey: Passkey
  applyWrite: ApplyPasskeyWrite
}) {
  const [removing, setRemoving] = createSignal(false)
  const [removeError, setRemoveError] = createSignal<string | null>(null)

  async function remove() {
    if (removing()) return
    const id = props.passkey.id
    setRemoving(true)
    setRemoveError(null)
    try {
      await api.deleteMyPasskey({ path: { passkeyId: id } })
      props.applyWrite((current) => current.filter((entry) => entry.id !== id))
    } catch (cause) {
      setRemoveError(errorMessage(cause, t("Couldn't remove passkey")))
    } finally {
      setRemoving(false)
    }
  }

  return (
    <ListItem>
      <div class="min-w-0 flex-1">
        <div class="truncate text-sm font-medium">
          {props.passkey.name || "Passkey"}
        </div>
        <p class="text-foreground-dim truncate text-xs">
          {t("Added")} {formatCalendarDate(props.passkey.createdAt)}
        </p>
      </div>
      <div class="flex shrink-0 items-center">
        <EditPasskeyDialog
          passkey={props.passkey}
          applyWrite={props.applyWrite}
        />
        <AlertDialog
          onOpenChange={(open) => {
            if (!open && !removing()) setRemoveError(null)
          }}
        >
          <AlertDialogTrigger
            render={(triggerProps) => (
              <Button
                {...triggerProps}
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("Remove passkey")}
                disabled={removing()}
              >
                <Trash2Icon class="size-3.5" />
              </Button>
            )}
          />
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("Remove this passkey?")}</AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  "You may need another sign-in method to access your account.",
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <Show when={removeError()}>
              <Callout tone="destructive">
                <CircleAlertIcon />
                <span>{removeError()}</span>
              </Callout>
            </Show>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={removing()}>
                {t("Cancel")}
              </AlertDialogCancel>
              <AlertDialogAction
                variant="destructive"
                onClick={(event) => {
                  event.preventDefault()
                  void remove()
                }}
                disabled={removing()}
              >
                {removing() ? t("Removing…") : t("Remove passkey")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>
    </ListItem>
  )
}

function EditPasskeyDialog(props: {
  passkey: Passkey
  applyWrite: ApplyPasskeyWrite
}) {
  const [open, setOpen] = createSignal(false)
  const currentName = () => props.passkey.name ?? ""
  const [name, setName] = createSignal("")
  const [pending, setPending] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)
  const dirty = createMemo(() => name().trim() !== currentName())

  async function rename() {
    if (pending()) return
    const nextName = name().trim()
    if (nextName === currentName()) {
      handleOpenChange(false)
      return
    }
    setPending(true)
    setError(null)
    try {
      const passkey = await api.updateMyPasskey({
        path: { passkeyId: props.passkey.id },
        body: { name: nextName || null },
      })
      setOpen(false)
      props.applyWrite((current) =>
        current.map((entry) => (entry.id === passkey.id ? passkey : entry)),
      )
    } catch (cause) {
      setError(errorMessage(cause, t("Couldn't rename passkey")))
    } finally {
      setPending(false)
    }
  }

  function handleOpenChange(next: boolean) {
    setOpen(next)
    // Every opening starts from the passkey's current name.
    if (next) {
      setName(currentName())
      setError(null)
    } else if (!pending()) setError(null)
  }

  return (
    <PasskeyNameDialog
      mode="edit"
      passkeyId={props.passkey.id}
      open={open()}
      name={name()}
      error={error()}
      busy={pending()}
      onOpenChange={handleOpenChange}
      onNameChange={setName}
      onSubmit={() => void rename()}
      submitAction={
        <FeedbackButton
          type="submit"
          variant="primary"
          size="sm"
          disabled={pending() || !dirty()}
          state={pending() ? "pending" : error() ? "error" : "idle"}
          pendingLabel={t("Saving…")}
          errorLabel={t("Try again")}
        >
          <SaveIcon />
          {t("Save")}
        </FeedbackButton>
      }
    />
  )
}
