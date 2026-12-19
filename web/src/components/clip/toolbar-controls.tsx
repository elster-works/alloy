import { Dynamic, type ComponentProps, type JSX } from "@solidjs/web"
import { type Component, For, omit, Show } from "solid-js"

import { t } from "@/i18n"
import type { MediaFilter } from "@/lib/contracts"
import { Chip } from "@/ui/components/chip"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import {
  ArrowDownUpIcon,
  CheckIcon,
  ChevronDownIcon,
  ClapperboardIcon,
  Clock3Icon,
  EyeIcon,
  HistoryIcon,
  type IconProps,
  ImageIcon,
  LayersIcon,
  TrophyIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

const TOOLBAR_CHIP_CLASS = cn(
  // Same ghost chip as the filter rail beside it, so both ends of the
  // toolbar read as one set of controls.
  "h-9 w-auto max-w-[10rem] min-w-0 justify-start gap-2 px-3 text-sm leading-4 font-medium text-foreground-muted hover:text-foreground",
  "max-md:gap-1 max-md:px-2.5",
  "[&_svg:not([class*='size-'])]:size-[18px]",
  "md:h-8 md:max-w-[10rem] md:gap-1.5 md:px-2.5 md:text-sm md:leading-4",
  "md:[&_svg:not([class*='size-'])]:size-4",
)

type ToolbarChipProps = ComponentProps<typeof Chip> & {
  icon: JSX.Element
  label: string
  menu?: boolean
}

/**
 * On mobile the chip is its icon alone, leaving the row to the filter rail
 * beside it; the label stays available to screen readers.
 */
export function ToolbarChipButton(props: ToolbarChipProps) {
  const rest = omit(props, "icon", "label", "menu", "class")
  return (
    <Chip variant="ghost" class={cn(TOOLBAR_CHIP_CLASS, props.class)} {...rest}>
      {props.icon}
      <span class="min-w-0 flex-1 truncate text-left max-md:sr-only">
        {props.label}
      </span>
      <Show when={props.menu}>
        <ChevronDownIcon class="size-3.5 max-md:hidden" />
      </Show>
    </Chip>
  )
}

type MenuOption<K extends string> = {
  key: K
  label: string
  icon: Component<IconProps>
}

type MenuChoice<K extends string> =
  | { href: (key: K) => string; label?: never; onChange?: never }
  | { href?: never; label: string; onChange: (key: K) => void }

/** Sort orders are links. Filters are actions, with their default first. */
export function ToolbarMenu<K extends string>(
  props: MenuChoice<K> & {
    value: K
    options: readonly MenuOption<K>[]
    contentClassName?: string
  },
) {
  const current = () =>
    props.options.find((item) => item.key === props.value) ?? props.options[0]
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={(triggerProps) => (
          <ToolbarChipButton
            {...triggerProps}
            menu
            icon={
              <Dynamic
                component={props.href ? ArrowDownUpIcon : current().icon}
              />
            }
            label={current().label}
            aria-label={props.label}
            data-active={
              !props.href && props.value !== props.options[0].key
                ? ""
                : undefined
            }
          />
        )}
      />
      <DropdownMenuContent
        align="end"
        sideOffset={6}
        class={cn("w-max! min-w-48! md:min-w-40!", props.contentClassName)}
      >
        <For each={props.options} keyed={(item) => item.key}>
          {(item) => {
            const active = () => item().key === props.value
            return (
              <DropdownMenuItem
                class="w-full pr-8 text-left whitespace-nowrap"
                onSelect={() => props.onChange?.(item().key)}
                render={
                  props.href
                    ? (link) => (
                        <a
                          {...link}
                          href={props.href?.(item().key)}
                          data-active={active() ? "true" : undefined}
                        />
                      )
                    : undefined
                }
              >
                <Dynamic component={item().icon} />
                {item().label}
                <Show when={active()}>
                  <CheckIcon class="absolute right-2.5" />
                </Show>
              </DropdownMenuItem>
            )
          }}
        </For>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

const MEDIA_OPTIONS: readonly MenuOption<MediaFilter>[] = [
  { key: "all", label: t("All media"), icon: LayersIcon },
  { key: "video", label: t("Clips"), icon: ClapperboardIcon },
  { key: "image", label: t("Screenshots"), icon: ImageIcon },
]

export function MediaFilterControl(props: {
  value: MediaFilter
  onChange: (value: MediaFilter) => void
}) {
  return (
    <ToolbarMenu {...props} options={MEDIA_OPTIONS} label={t("Media type")} />
  )
}

const SORT_ICONS = {
  recent: Clock3Icon,
  oldest: HistoryIcon,
  top: TrophyIcon,
  views: EyeIcon,
}

export type SortDropdownOption<K extends keyof typeof SORT_ICONS> = {
  key: K
  label: string
}

export function SortDropdown<K extends keyof typeof SORT_ICONS>(props: {
  value: K
  options: readonly SortDropdownOption<K>[]
  href: (key: K) => string
  contentClassName?: string
}) {
  return (
    <div class="flex items-center gap-1.5">
      <ToolbarMenu
        {...props}
        options={props.options.map((option) => ({
          ...option,
          icon: SORT_ICONS[option.key],
        }))}
      />
    </div>
  )
}
