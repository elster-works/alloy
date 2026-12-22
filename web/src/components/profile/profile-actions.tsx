import { revalidate } from "@solidjs/router"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { ProfileViewer } from "@/api/schema.gen"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { useDialogAction } from "@/lib/use-action-feedback"
import { getUserProfileViewer, searchUsers } from "@/lib/user-queries"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { BanIcon, ShieldOffIcon } from "@/ui/icons"

/**
 * Block, or Unblock once blocked. One button for both, so the focus stays on
 * it when the confirmation closes. Both calls need `profile:write`; the
 * caller leaves this out for viewers who can't make them.
 */
export function ProfileActions(props: {
  targetHandle: string
  viewer: ProfileViewer
  onChange: (next: ProfileViewer) => void
}) {
  const [unblocking, setUnblocking] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)
  const [confirming, setConfirming] = createSignal(false)
  const blocking = useDialogAction()

  // People search hides both sides of a block from each other.
  const refresh = () =>
    revalidate([
      getUserProfileViewer.keyFor(props.targetHandle),
      searchUsers.key,
    ])

  const block = () => {
    const username = props.targetHandle
    blocking.submit(async () => {
      await api.blockUser({ path: { username } })
      props.onChange({ ...props.viewer, isBlocked: true })
      refresh()
      setConfirming(false)
    }, t("Couldn't block user"))
  }

  // Optimistic: the button changes at once and comes back if the call fails.
  const unblock = async (previous: ProfileViewer) => {
    setUnblocking(true)
    setError(null)
    props.onChange({ ...previous, isBlocked: false })
    try {
      await api.unblockUser({ path: { username: props.targetHandle } })
      refresh()
    } catch (cause) {
      setError(errorMessage(cause, t("Something went wrong")))
      props.onChange(previous)
    } finally {
      setUnblocking(false)
    }
  }

  const label = () => (props.viewer.isBlocked ? t("Unblock") : t("Block"))

  return (
    <>
      <FeedbackButton
        type="button"
        variant="ghost"
        size="sm"
        aria-label={label()}
        title={error() ?? label()}
        onClick={() => {
          if (unblocking()) return
          if (props.viewer.isBlocked) void unblock(props.viewer)
          else setConfirming(true)
        }}
        disabled={unblocking()}
        state={unblocking() ? "pending" : error() ? "error" : "idle"}
        pendingLabel={t("Unblocking…")}
        errorLabel={t("Try again")}
      >
        <Show when={props.viewer.isBlocked} fallback={<BanIcon />}>
          <ShieldOffIcon />
        </Show>
        {label()}
      </FeedbackButton>
      <ConfirmActionDialog
        open={confirming()}
        onOpenChange={(open) => {
          setConfirming(open)
          if (!open) blocking.clearError()
        }}
        title={t("Block @{handle}?", { handle: props.targetHandle })}
        description={t(
          "You can no longer find each other when tagging people, and their profile opens behind a warning. You both still see each other's clips and profiles.",
        )}
        confirmLabel={t("Block")}
        pendingLabel={t("Blocking…")}
        confirmVariant="destructive"
        pending={blocking.pending()}
        error={blocking.error()}
        onConfirm={block}
      />
    </>
  )
}
