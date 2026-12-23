import type { JSX } from "@solidjs/web"
import { Show } from "solid-js"

const LABEL_CLASS = "text-foreground-muted text-xs font-semibold"

/** One labelled field of the clip sheet, with its error below. */
export function ClipMetadataSection(props: {
  label: string
  /** The id of the control, for a field that is a single one. */
  for?: string
  /** A short note at the end of the label's row. */
  status?: JSX.Element
  error?: string | null
  errorId?: string
  children: JSX.Element
}) {
  return (
    <div class="flex min-w-0 flex-col gap-2">
      <div class="flex h-4 items-center justify-between gap-2">
        <Show
          when={props.for}
          fallback={<span class={LABEL_CLASS}>{props.label}</span>}
        >
          {(id) => (
            <label for={id()} class={LABEL_CLASS}>
              {props.label}
            </label>
          )}
        </Show>
        {props.status}
      </div>
      {props.children}
      {/* Why the field can't be saved, announced as soon as it applies. */}
      <Show when={props.error}>
        {(message) => (
          <p id={props.errorId} role="alert" class="text-destructive text-xs">
            {message()}
          </p>
        )}
      </Show>
    </div>
  )
}
