import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminPasskeyLink } from "@/api/schema.gen"
import { t } from "@/i18n"
import { copyTextToClipboard } from "@/lib/clipboard"
import { errorMessage } from "@/lib/error-message"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { FieldError } from "@/ui/components/field"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogClose,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
  ResponsiveDialogTrigger,
} from "@/ui/components/responsive-dialog"
import { CopyIcon, LinkIcon, UserPlusIcon } from "@/ui/icons"

import { createMutation } from "./admin-mutation"
import type { AdminUserRow } from "./admin-user-data"

type LinkCopy = {
  /** Asks before making the link. */
  confirmTitle: string
  confirmDescription: string
  /** Shown with the link once it exists. */
  resultTitle: string
  resultDescription: string
}

/**
 * Asks before making a passkey link, then shows it with a button to copy it.
 * The server keeps only the link's hash, so this is the one time it can be
 * read. Lives inside the dialog content, so each open starts over.
 */
function PasskeyLinkFlow(props: {
  copy: LinkCopy
  create: () => Promise<AdminPasskeyLink>
}) {
  const link = createMutation(() => props.create())
  const error = () =>
    link.error()
      ? errorMessage(link.error(), t("Couldn't create the link"))
      : null

  return (
    <Show
      when={link.data()}
      fallback={
        <>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {props.copy.confirmTitle}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {props.copy.confirmDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <Show when={error()}>
            <ResponsiveDialogBody>
              <FieldError>{error()}</FieldError>
            </ResponsiveDialogBody>
          </Show>
          <ResponsiveDialogFooter>
            <ResponsiveDialogClose
              render={(closeProps) => (
                <Button
                  {...closeProps}
                  type="button"
                  variant="ghost"
                  disabled={link.pending()}
                />
              )}
            >
              {t("Cancel")}
            </ResponsiveDialogClose>
            <FeedbackButton
              type="button"
              state={link.pending() ? "pending" : error() ? "error" : "idle"}
              pendingLabel={t("Creating…")}
              errorLabel={t("Try again")}
              disabled={link.pending()}
              onClick={() => link.mutate()}
            >
              <LinkIcon />
              {t("Create link")}
            </FeedbackButton>
          </ResponsiveDialogFooter>
        </>
      }
    >
      {(created) => (
        <PasskeyLinkResult
          title={props.copy.resultTitle}
          description={props.copy.resultDescription}
          url={created().url}
        />
      )}
    </Show>
  )
}

function PasskeyLinkResult(props: {
  title: string
  description: string
  url: string
}) {
  const copyFeedback = useActionFeedback()
  const copy = () =>
    copyFeedback.run(async () => {
      if (!(await copyTextToClipboard(props.url, { action: "copy link" }))) {
        throw new Error(t("Couldn't copy link"))
      }
    }, t("Couldn't copy link"))
  const copyError = () => {
    const feedback = copyFeedback.feedback()
    return feedback.state === "error" ? feedback.message : null
  }

  return (
    <>
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>{props.title}</ResponsiveDialogTitle>
        <ResponsiveDialogDescription>
          {props.description}
        </ResponsiveDialogDescription>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-3">
        <code class="bg-surface-sunken text-foreground block rounded-md p-3 font-mono text-sm break-all select-all">
          {props.url}
        </code>
        <FieldError>{copyError()}</FieldError>
      </ResponsiveDialogBody>
      <ResponsiveDialogFooter>
        <ResponsiveDialogClose
          render={(closeProps) => (
            <Button {...closeProps} type="button" variant="ghost" />
          )}
        >
          {t("Done")}
        </ResponsiveDialogClose>
        <FeedbackButton
          type="button"
          state={copyFeedback.feedback().state}
          pendingLabel={t("Copying…")}
          successLabel={t("Copied")}
          errorLabel={t("Try again")}
          onClick={() => void copy()}
        >
          <CopyIcon />
          {t("Copy link")}
        </FeedbackButton>
      </ResponsiveDialogFooter>
    </>
  )
}

function PasskeyLinkDialogContent(props: { children: JSX.Element }) {
  return (
    <ResponsiveDialogContent variant="secondary">
      {props.children}
    </ResponsiveDialogContent>
  )
}

/**
 * Makes an invite: a link that lets one person create an account with a
 * username and a passkey, also while registrations are closed.
 */
export function InviteDialog() {
  const [open, setOpen] = createSignal(false)

  return (
    <ResponsiveDialog open={open()} onOpenChange={setOpen}>
      <ResponsiveDialogTrigger
        render={(triggerProps) => (
          <Button
            {...triggerProps}
            variant="secondary"
            size="icon"
            aria-label={t("Invite someone")}
          >
            <UserPlusIcon />
          </Button>
        )}
      />
      <PasskeyLinkDialogContent>
        <PasskeyLinkFlow
          create={() => api.createAdminInvite()}
          copy={{
            confirmTitle: t("Invite someone"),
            confirmDescription: t(
              "Create a one-time link to register an account with a passkey.",
            ),
            resultTitle: t("Invite link"),
            resultDescription: t(
              "Single-use, expires in 7 days. Won't be shown again.",
            ),
          }}
        />
      </PasskeyLinkDialogContent>
    </ResponsiveDialog>
  )
}

/**
 * Makes a passkey link for an account, for someone who lost their passkeys.
 */
export function PasskeyLinkDialog(props: {
  user: AdminUserRow
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <PasskeyLinkDialogContent>
        <PasskeyLinkFlow
          create={() =>
            api.createAdminUserPasskeyLink({ path: { userId: props.user.id } })
          }
          copy={{
            confirmTitle: t("Create a passkey link for {username}?", {
              username: props.user.username,
            }),
            confirmDescription: t(
              "Lets the recipient add a passkey and sign in. Replaces any earlier link.",
            ),
            resultTitle: t("Passkey link for {username}", {
              username: props.user.username,
            }),
            resultDescription: t(
              "Single-use, expires in 1 hour. Won't be shown again.",
            ),
          }}
        />
      </PasskeyLinkDialogContent>
    </ResponsiveDialog>
  )
}
