import type { JSX } from "@solidjs/web"
import { createContext, createUniqueId, Show, useContext } from "solid-js"
import type { Accessor } from "solid-js"

import { InfoTooltip } from "@/ui/components/info-tooltip"
import { cn } from "@/ui/lib/utils"

// null outside a row's control slot; `undefined` would make the context
// required. An accessor, because a row's `htmlFor` may change.
const SettingRowLabelContext = createContext<Accessor<string | null> | null>(
  null,
)

/**
 * Id of the enclosing {@link SettingRow}'s title, for a control that has no
 * name of its own. Reads undefined outside a row's control slot and in rows
 * that bind the title with `for`.
 */
export function useSettingRowLabelId(): Accessor<string | undefined> {
  const labelId = useContext(SettingRowLabelContext)
  return () => labelId?.() ?? undefined
}

/**
 * Stack of {@link SettingRow}s. The hairline dividers and the collapsed padding
 * at the group's edges come from `:first-child`/`:last-child`, so this must hold
 * rows and nothing else: a stray sibling takes the edge treatment itself and
 * leaves the row beside it with a divider that separates nothing. Content that
 * belongs to a single row (a warning, a validation message) goes in that row's
 * `footer` instead of next to it.
 */
export function SettingRows(props: { children: JSX.Element; class?: string }) {
  return <div class={cn("flex flex-col", props.class)}>{props.children}</div>
}

/**
 * Compact settings row: title (+ optional description) on the left, a control on
 * the right. Stack these inside {@link SettingRows} to get the sectioned list.
 * Without `htmlFor`, a Switch or Slider in the control slot is named by the
 * title through `aria-labelledby` unless it carries its own label.
 */
export function SettingRow(props: {
  title: JSX.Element
  /** Technical nuance shown in a tooltip beside the title. */
  hint?: JSX.Element
  description?: JSX.Element
  /** Full-width content below the row, e.g. a callout about this setting. */
  footer?: JSX.Element
  /** When set, the title renders as a <label> bound to this control id. */
  htmlFor?: string
  /** Vertical alignment of the control against the text block. */
  align?: "center" | "start"
  /**
   * Put the control under the text while the row is narrower than `@lg`. For
   * controls too wide to share a phone's line with the copy, such as a select
   * or a text input; size them `w-full @lg:w-*` so they fill the stacked row.
   */
  stack?: boolean
  /** The control rendered on the right. */
  children: JSX.Element
  class?: string
}) {
  const titleId = createUniqueId()

  return (
    <div
      class={cn(
        "not-last:border-border flex flex-col gap-3 py-4 not-last:border-b first:pt-0 last:pb-0",
        props.stack && "@container",
        props.class,
      )}
    >
      <div
        class={cn(
          "flex justify-between gap-4",
          (props.align ?? "center") === "center"
            ? "items-center"
            : "items-start",
          props.stack &&
            "@max-lg:flex-col @max-lg:items-stretch @max-lg:gap-2.5",
        )}
      >
        <div class="min-w-0">
          <div class="flex items-center gap-1.5">
            <Show
              when={props.htmlFor}
              fallback={
                <div id={titleId} class="text-sm font-medium">
                  {props.title}
                </div>
              }
            >
              {(htmlFor) => (
                <label id={titleId} for={htmlFor()} class="text-sm font-medium">
                  {props.title}
                </label>
              )}
            </Show>
            <Show when={props.hint}>
              {(hint) => <InfoTooltip>{hint()}</InfoTooltip>}
            </Show>
          </div>
          <Show when={props.description}>
            <p class="text-foreground-dim mt-1 text-xs">{props.description}</p>
          </Show>
        </div>
        <div class="shrink-0">
          <SettingRowLabelContext
            value={() => (props.htmlFor ? null : titleId)}
          >
            {props.children}
          </SettingRowLabelContext>
        </div>
      </div>
      {props.footer}
    </div>
  )
}
