import type { ComponentProps, JSX } from "@solidjs/web"
import { For, Show } from "solid-js"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import {
  ArrowDownUpIcon,
  CheckIcon,
  Clock3Icon,
  EyeIcon,
  HistoryIcon,
  TrophyIcon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { ToolbarChipTrigger } from "./toolbar-controls"

export type SortDropdownOption<K extends string> = {
  key: K
  label: string
  icon?: JSX.Element
}

/**
 * Renders a menu item as a link: spread `props` on it.
 *
 *   (props) => <a {...props} href={href} />
 */
type SortDropdownOptionRender = NonNullable<
  ComponentProps<typeof DropdownMenuItem>["render"]
>

type SortDropdownProps<K extends string> = {
  value: K
  options: ReadonlyArray<SortDropdownOption<K>>
  contentClassName?: string
  /**
   * Render the navigation target for an option as a link. Keeping the route
   * wiring at the call site lets a single dropdown serve different routes
   * (profile sort, home top-clips window, ...) without duplication.
   */
  renderOptionLink: (
    option: SortDropdownOption<K>,
    active: boolean,
  ) => SortDropdownOptionRender
}

export function SortDropdown<K extends string>(props: SortDropdownProps<K>) {
  const current = () =>
    props.options.find((o) => o.key === props.value) ?? props.options[0]

  return (
    <div class="flex items-center gap-1.5">
      <DropdownMenu>
        <DropdownMenuTrigger
          render={(triggerProps) => (
            // One sort glyph on the trigger says what the control does; the
            // menu's own icons tell the orders apart.
            <ToolbarChipTrigger
              {...triggerProps}
              icon={<ArrowDownUpIcon />}
              label={current()?.label}
            />
          )}
        />
        <DropdownMenuContent
          align="end"
          sideOffset={6}
          class={cn("w-max! min-w-48! md:min-w-40!", props.contentClassName)}
        >
          <For each={props.options} keyed={(opt) => opt.key}>
            {(opt) => (
              <DropdownMenuItem
                class="w-full pr-8 text-left whitespace-nowrap"
                render={(itemProps, state) =>
                  props.renderOptionLink(opt(), opt().key === props.value)(
                    itemProps,
                    state,
                  )
                }
              >
                {opt().icon ?? defaultSortIcon(opt().key)}
                {opt().label}
                <Show when={opt().key === props.value}>
                  <CheckIcon class="absolute right-2.5" />
                </Show>
              </DropdownMenuItem>
            )}
          </For>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

function defaultSortIcon(key: string | undefined) {
  switch (key) {
    case "recent":
      return <Clock3Icon />
    case "oldest":
      return <HistoryIcon />
    case "top":
      return <TrophyIcon />
    case "views":
      return <EyeIcon />
    default:
      return null
  }
}
