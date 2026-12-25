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
import { useDialogAction } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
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
  KeyRoundIcon,
  PencilIcon,
  PlusIcon,
  SaveIcon,
  Trash2Icon,
} from "@/ui/icons"

import { SettingsEmpty } from "./settings-empty"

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
      description={t(
        "Sign in without a password using your device or hardware key.",
      )}
      action={<PasskeyNameDialog applyWrite={props.applyWrite} />}
    >
      <Show
        when={props.passkeys.length > 0}
        fallback={
          <SettingsEmpty
            compact
            icon={KeyRoundIcon}
            title={t("No passkeys yet.")}
          />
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

function PasskeyNameDialog(props: {
  passkey?: Passkey
  applyWrite: ApplyPasskeyWrite
}) {
  const [open, setOpen] = createSignal(false)
  const [name, setName] = createSignal("")
  // Keep the action alive if the dialog closes during registration.
  const { pending, error, submit, clearError } = useDialogAction()
  const isAdd = () => !props.passkey
  const unchanged = createMemo(
    () => !isAdd() && name().trim() === (props.passkey?.name ?? ""),
  )
  const fieldId = () =>
    props.passkey ? `passkey-name-${props.passkey.id}` : "passkey-name"

  function handleOpenChange(next: boolean) {
    setOpen(next)
    // Keep an unfinished registration name, but restart a rename from the saved one.
    if (next && props.passkey) {
      setName(props.passkey.name ?? "")
      clearError()
    } else if (!next && !pending()) clearError()
  }

  function save() {
    if (pending()) return
    if (unchanged()) {
      handleOpenChange(false)
      return
    }
    const current = props.passkey
    submit(
      async () => {
        const saved = current
          ? await api.updateMyPasskey({
              path: { passkeyId: current.id },
              body: { name: name().trim() || null },
            })
          : await addPasskeyWithLabel({ label: name() }).catch(
              (cause: unknown) => {
                throw registrationError(cause, t("Passkey registration failed"))
              },
            )
        setOpen(false)
        if (!current) setName("")
        props.applyWrite((list) =>
          current
            ? list.map((entry) => (entry.id === saved.id ? saved : entry))
            : [...list, saved],
        )
      },
      current ? t("Couldn't rename passkey") : t("Couldn't register passkey"),
    )
  }

  return (
    <Dialog open={open()} onOpenChange={handleOpenChange}>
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
            save()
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
                value={name()}
                maxCharacters={64}
                counter
                placeholder={t("e.g. Laptop, YubiKey")}
                onInput={(e) => setName(e.currentTarget.value)}
                disabled={pending()}
              />
            </Field>
            <Show when={error()}>
              <Callout tone="destructive" class="mt-3 text-xs">
                <CircleAlertIcon />
                <span>{error()}</span>
              </Callout>
            </Show>
          </DialogBody>
          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={pending()}
              onClick={() => handleOpenChange(false)}
            >
              {t("Cancel")}
            </Button>
            <FeedbackButton
              type="submit"
              variant="primary"
              size="sm"
              disabled={unchanged()}
              state={pending() ? "pending" : error() ? "error" : "idle"}
              pendingLabel={
                isAdd() ? t("Waiting for authenticator…") : t("Saving…")
              }
              errorLabel={t("Try again")}
            >
              <Show
                when={isAdd()}
                fallback={
                  <>
                    <SaveIcon />
                    {t("Save")}
                  </>
                }
              >
                {t("Register")}
              </Show>
            </FeedbackButton>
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
  const [open, setOpen] = createSignal(false)
  const { pending, error, submit, clearError } = useDialogAction()

  function remove() {
    const id = props.passkey.id
    submit(async () => {
      await api.deleteMyPasskey({ path: { passkeyId: id } })
      props.applyWrite((current) => current.filter((entry) => entry.id !== id))
    }, t("Couldn't remove passkey"))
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
        <PasskeyNameDialog
          passkey={props.passkey}
          applyWrite={props.applyWrite}
        />
        <ConfirmActionDialog
          confirmVariant="destructive"
          renderTrigger={(triggerProps) => (
            <Button
              {...triggerProps}
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={t("Remove passkey")}
              disabled={pending()}
            >
              <Trash2Icon class="size-3.5" />
            </Button>
          )}
          open={open()}
          onOpenChange={(next) => {
            setOpen(next)
            if (!next) clearError()
          }}
          title={t("Remove this passkey?")}
          description={t(
            "You may need another sign-in method to access your account.",
          )}
          confirmLabel={t("Remove passkey")}
          pendingLabel={t("Removing…")}
          pending={pending()}
          onConfirm={remove}
        >
          <Show when={error()}>
            <Callout tone="destructive">
              <CircleAlertIcon />
              <span>{error()}</span>
            </Callout>
          </Show>
        </ConfirmActionDialog>
      </div>
    </ListItem>
  )
}
