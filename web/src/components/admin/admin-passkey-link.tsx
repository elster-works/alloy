import { createMemo, createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminUser } from "@/api/schema.gen"
import { t } from "@/i18n"
import { copyTextToClipboard } from "@/lib/clipboard"
import { useActionFeedback, useDialogAction } from "@/lib/use-action-feedback"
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

import { AdminDialogFooter } from "./admin-dialog-footer"

export function InviteDialog() {
  const [open, setOpen] = createSignal(false)
  return <PasskeyLinkDialog open={open()} onOpenChange={setOpen} />
}

export function PasskeyLinkDialog(props: {
  user?: AdminUser
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  // Keep the result through the exit animation. Reopening during it must
  // still discard the old link and any request that has yet to resolve.
  const session = createMemo((previous?: { user?: AdminUser }) =>
    props.open ? { user: props.user } : previous,
  )
  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <Show when={!props.user}>
        <ResponsiveDialogTrigger
          render={(triggerProps) => (
            <Button
              {...triggerProps}
              variant="secondary"
              aria-label={t("Invite someone")}
            >
              <UserPlusIcon />
              {t("Invite someone")}
            </Button>
          )}
        />
      </Show>
      <ResponsiveDialogContent variant="secondary">
        <Show when={session()} keyed>
          {(target) => <PasskeyLinkFlow user={target.user} />}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

function PasskeyLinkFlow(props: { user?: AdminUser }) {
  const link = useDialogAction()
  const [url, setUrl] = createSignal<string | null>(null)
  const create = () =>
    link.submit(async () => {
      const created = props.user
        ? await api.createAdminUserPasskeyLink({
            path: { userId: props.user.id },
          })
        : await api.createAdminInvite()
      setUrl(created.url)
    }, t("Couldn't create the link"))

  return (
    <Show
      when={url()}
      fallback={
        <>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {props.user
                ? t("Create a passkey link for {username}?", {
                    username: props.user.username,
                  })
                : t("Invite someone")}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {props.user
                ? t(
                    "Lets the recipient add a passkey and sign in. Replaces any earlier link.",
                  )
                : t(
                    "Create a one-time link to register an account with a passkey.",
                  )}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <Show when={link.error()}>
            <ResponsiveDialogBody>
              <FieldError>{link.error()}</FieldError>
            </ResponsiveDialogBody>
          </Show>
          <AdminDialogFooter
            pending={link.pending()}
            failed={Boolean(link.error())}
            pendingLabel={t("Creating…")}
            onConfirm={create}
          >
            <LinkIcon />
            {t("Create link")}
          </AdminDialogFooter>
        </>
      }
    >
      {(created) => (
        <PasskeyLinkResult
          title={
            props.user
              ? t("Passkey link for {username}", {
                  username: props.user.username,
                })
              : t("Invite link")
          }
          description={
            props.user
              ? t("Single-use, expires in 1 hour. Won't be shown again.")
              : t("Single-use, expires in 7 days. Won't be shown again.")
          }
          url={created()}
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
        <FieldError>{copyFeedback.feedback().message}</FieldError>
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
