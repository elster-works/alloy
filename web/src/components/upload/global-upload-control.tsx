import { Show } from "solid-js"

import { t } from "@/i18n"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { PlusIcon, UploadIcon } from "@/ui/icons"

import { ACCEPT_LIST } from "./new-clip-helpers"
import { useWebUploadActionContext } from "./upload-flow-controls"

type GlobalUploadControlVariant = "floating" | "mobile"

/**
 * Global "Upload" entry point, mounted wherever the app exposes the upload
 * affordance. It picks a file and hands it to the shared full-screen editor
 * flow. Selection state lives above every trigger so the initiating button
 * can unmount while the editor is open without discarding the selected file.
 */
export function GlobalUploadControl(props: {
  variant: GlobalUploadControlVariant
}) {
  const webUploadAction = useWebUploadActionContext()
  let input: HTMLInputElement | undefined

  const triggerClassName = () =>
    props.variant === "mobile"
      ? "size-12 place-self-center rounded-full p-0 [&_svg]:!size-[22px]"
      : "h-11 rounded-full px-5 text-sm [&_svg]:!size-[18px]"
  const triggerLabel = t("Upload media")

  const pending = () => webUploadAction.picking || webUploadAction.publishing
  return (
    <>
      <input
        ref={(element) => (input = element)}
        type="file"
        accept={ACCEPT_LIST}
        class="hidden"
        onChange={(event) => {
          const file = event.currentTarget.files?.[0] ?? null
          event.currentTarget.value = ""
          void webUploadAction.select(file)
        }}
      />
      <FeedbackButton
        type="button"
        variant="primary"
        size="sm"
        class={triggerClassName()}
        disabled={
          !webUploadAction.available ||
          pending() ||
          webUploadAction.selected !== null ||
          webUploadAction.blocked !== null
        }
        state={pending() ? "pending" : webUploadAction.error ? "error" : "idle"}
        errorLabel={
          props.variant === "mobile" ? (
            <span class="sr-only">{t("Try again")}</span>
          ) : undefined
        }
        title={webUploadAction.error ?? triggerLabel}
        onClick={() => {
          input?.click()
        }}
      >
        <UploadTriggerContent iconOnly={props.variant === "mobile"} />
      </FeedbackButton>
    </>
  )
}

function UploadTriggerContent(props: { iconOnly?: boolean }) {
  return (
    <>
      <Show when={props.iconOnly} fallback={<UploadIcon />}>
        <PlusIcon />
      </Show>
      <span class={props.iconOnly ? "sr-only" : undefined}>{t("Upload")}</span>
    </>
  )
}
