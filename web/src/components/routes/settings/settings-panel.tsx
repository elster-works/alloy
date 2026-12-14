import type { JSX } from "@solidjs/web"
import { children, For, Show } from "solid-js"

import { useRegisterSettingsSection } from "@/components/routes/settings/settings-sections-context"
import { t } from "@/i18n"
import { InfoTooltip } from "@/ui/components/info-tooltip"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { SettingRow } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"

/**
 * Stacks the subsections of a panel. Sections are separated by whitespace and
 * heading weight alone: the only rules in a panel are the hairlines between
 * adjacent rows, so every visible divider has the same spacing around it.
 */
export function SettingsSections(props: { children: JSX.Element }) {
  return <div class="flex flex-col gap-10">{props.children}</div>
}

/**
 * A titled block within a settings page. Registers itself with
 * {@link SettingsSectionsProvider} so the sidebar can list it under the active
 * category, which is why `id` has to be stable and unique within its panel.
 */
export function SettingsSubsection(props: {
  id: string
  title: string
  /**
   * Keeps the title for the sidebar and assistive tech but doesn't print
   * it, for a panel whose only section would repeat the panel's heading.
   */
  titleHidden?: boolean
  /** Technical nuance shown in a tooltip beside the heading. */
  hint?: JSX.Element
  /** Optional button for the section, e.g. the one that adds to its list. */
  action?: JSX.Element
  children?: JSX.Element
}) {
  const register = useRegisterSettingsSection(props)

  return (
    <section
      id={`settings-section-${props.id}`}
      ref={register}
      class="flex scroll-mt-6 flex-col gap-4 sm:scroll-mt-8"
    >
      <Show
        when={!props.titleHidden || props.action}
        fallback={<h3 class="sr-only">{props.title}</h3>}
      >
        <SettingsIntro action={props.action}>
          <div class="flex items-center gap-1.5">
            <h3
              class={[
                "text-foreground text-lg font-semibold tracking-[var(--tracking-tight)]",
                { "sr-only": props.titleHidden ?? false },
              ]}
            >
              {props.title}
            </h3>
            <Show when={props.hint && !props.titleHidden}>
              {(hint) => <InfoTooltip>{hint()}</InfoTooltip>}
            </Show>
          </div>
        </SettingsIntro>
      </Show>
      {props.children}
    </section>
  )
}

/**
 * Copy with the button that acts on what it describes, such as a section's
 * heading and description and its create button. In a narrow panel the button
 * takes the full row under the copy, so its label never fights the text for
 * width; once the panel has room it moves beside the copy, centered on all of
 * it. Section actions use the secondary button style; primary is reserved for
 * submitting a dialog or the save bar.
 */
export function SettingsIntro(props: {
  children?: JSX.Element
  action?: JSX.Element
}) {
  // Resolved once: a `<Show>` reading `props.children` twice would build the
  // elements twice.
  const copy = children(() => props.children)
  const action = children(() => props.action)
  return (
    <div class="text-foreground-muted @container">
      <div class="flex flex-col gap-3 @xl:flex-row @xl:items-center @xl:justify-between @xl:gap-6">
        <Show when={copy()}>
          <div class="flex min-w-0 flex-col gap-1 text-sm">{copy()}</div>
        </Show>
        <Show when={action()}>
          <div class="shrink-0 [&>button]:w-full @xl:[&>button]:w-auto">
            {action()}
          </div>
        </Show>
      </div>
    </div>
  )
}

export function ToggleRow(props: {
  title: string
  hint?: JSX.Element
  description?: JSX.Element
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <SettingRow
      title={props.title}
      hint={props.hint}
      description={props.description}
      align={props.description ? "start" : "center"}
    >
      <Switch
        checked={props.checked}
        onCheckedChange={(checked) => props.onCheckedChange(checked)}
      />
    </SettingRow>
  )
}

export function ChoiceRow<T extends string | number>(props: {
  title: string
  hint?: string
  id: string
  value: T
  options: readonly T[]
  getOptionLabel: (option: T) => string
  unavailable?: (option: T) => boolean
  triggerClass?: string
  stack?: boolean
  footer?: JSX.Element
  onChange: (value: T) => void
}) {
  return (
    <SettingRow
      title={props.title}
      hint={props.hint}
      htmlFor={props.id}
      stack={props.stack ?? true}
      footer={props.footer}
    >
      <Select
        value={String(props.value)}
        onValueChange={(next) => {
          const option = props.options.find(
            (candidate) => String(candidate) === next,
          )
          if (option !== undefined) props.onChange(option)
        }}
      >
        <SelectTrigger
          id={props.id}
          size="sm"
          class={props.triggerClass ?? "w-full @lg:w-48"}
        >
          <SelectValue>{props.getOptionLabel(props.value)}</SelectValue>
        </SelectTrigger>
        <SelectContent align="end">
          <For each={props.options}>
            {(option) => {
              const disabled = () => props.unavailable?.(option) ?? false
              return (
                <SelectItem value={String(option)} disabled={disabled()}>
                  {props.getOptionLabel(option)}
                  {disabled() ? ` ${t("(unavailable)")}` : ""}
                </SelectItem>
              )
            }}
          </For>
        </SelectContent>
      </Select>
    </SettingRow>
  )
}
