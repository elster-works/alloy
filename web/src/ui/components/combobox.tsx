import type { ComponentProps, JSX } from "@solidjs/web"
import {
  Combobox as ComboboxPrimitive,
  ComboboxContent as ComboboxContentPrimitive,
  ComboboxEmpty as ComboboxEmptyPrimitive,
  ComboboxGroup,
  ComboboxGroupLabel as ComboboxGroupLabelPrimitive,
  ComboboxInput as ComboboxInputPrimitive,
  ComboboxItem as ComboboxItemPrimitive,
  ComboboxItemIndicator,
  ComboboxList as ComboboxListPrimitive,
} from "@ui-sdk/solid/combobox"
import { omit } from "solid-js"

import { InputGroup, InputGroupInput } from "@/ui/components/input-group"
import {
  POPUP_MOTION_CLASS_NAME,
  resolveAnchor,
  type PopupAnchor,
} from "@/ui/components/popover"
import { CheckIcon } from "@/ui/icons"
import { styledProps } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

function ComboboxInput(
  props: WithClass<ComponentProps<typeof ComboboxInputPrimitive>> & {
    children?: JSX.Element
  },
) {
  const rest = omit(props, "class", "children", "disabled")
  return (
    <InputGroup
      class={cn(
        "w-auto",
        // UI SDK keeps the input's own `data-slot="combobox-input"`, so the
        // group's `input-group-control` focus ring is repeated for it here.
        "has-[[data-slot=combobox-input]:focus-visible]:border-accent-border has-[[data-slot=combobox-input]:focus-visible]:bg-surface-raised has-[[data-slot=combobox-input]:focus-visible]:ring-2 has-[[data-slot=combobox-input]:focus-visible]:ring-accent-border/20 has-[[data-slot=combobox-input]:focus-visible]:ring-inset",
        props.class,
      )}
    >
      <ComboboxInputPrimitive
        render={(inputProps) => (
          <InputGroupInput {...inputProps} disabled={props.disabled ?? false} />
        )}
        {...rest}
      />
      {props.children}
    </InputGroup>
  )
}

function ComboboxContent(
  props: WithClass<
    Omit<ComponentProps<typeof ComboboxContentPrimitive>, "anchor">
  > & { anchor?: PopupAnchor },
) {
  const rest = omit(
    props,
    "class",
    "side",
    "sideOffset",
    "align",
    "alignOffset",
    "anchor",
  )
  return (
    <ComboboxContentPrimitive
      side={props.side ?? "bottom"}
      sideOffset={props.sideOffset ?? 6}
      align={props.align ?? "start"}
      alignOffset={props.alignOffset ?? 0}
      anchor={resolveAnchor(props.anchor)}
      data-chips={String(!!props.anchor)}
      class={cn(
        "group/combobox-content relative max-h-(--available-height) w-(--anchor-width) max-w-(--available-width) min-w-[calc(var(--anchor-width)+--spacing(7))] origin-(--transform-origin) overflow-hidden rounded-lg bg-popover text-popover-foreground shadow-md ring-1 ring-foreground/10 data-[chips=true]:min-w-(--anchor-width) *:data-[slot=input-group]:m-1 *:data-[slot=input-group]:mb-0 *:data-[slot=input-group]:h-8 *:data-[slot=input-group]:border-input/30 *:data-[slot=input-group]:bg-input/30 *:data-[slot=input-group]:shadow-none",
        // The list reads the popup's room, which doesn't inherit.
        "[--list-height:var(--available-height)]",
        POPUP_MOTION_CLASS_NAME,
        props.class,
      )}
      {...rest}
    />
  )
}

function ComboboxList(
  props: WithClass<ComponentProps<typeof ComboboxListPrimitive>>,
) {
  return (
    <ComboboxListPrimitive
      {...styledProps(
        props,
        "max-h-[min(calc(--spacing(72)---spacing(9)),calc(var(--list-height)---spacing(9)))] scroll-py-1 overflow-y-auto overscroll-contain p-1 has-data-empty:p-0",
      )}
    />
  )
}

function ComboboxItem<T>(
  props: WithClass<ComponentProps<typeof ComboboxItemPrimitive<T>>>,
) {
  const rest = omit(props, "class", "children")
  return (
    <ComboboxItemPrimitive<T>
      class={cn(
        "relative flex w-full cursor-default items-center gap-2 rounded-md py-1 pr-8 pl-1.5 text-sm outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground not-data-[variant=destructive]:data-highlighted:**:text-accent-foreground data-disabled:pointer-events-none data-disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        props.class,
      )}
      {...rest}
    >
      {props.children}
      <ComboboxItemIndicator class="pointer-events-none absolute right-2 flex size-4 items-center justify-center">
        <CheckIcon class="pointer-events-none" />
      </ComboboxItemIndicator>
    </ComboboxItemPrimitive>
  )
}

function ComboboxGroupLabel(
  props: WithClass<ComponentProps<typeof ComboboxGroupLabelPrimitive>>,
) {
  return (
    <ComboboxGroupLabelPrimitive
      {...styledProps(
        props,
        "px-2.5 py-1.5 text-xs font-medium text-muted-foreground",
      )}
    />
  )
}

/** Shown while no option matches; UI SDK sets `data-empty` on it then. */
function ComboboxEmpty(
  props: WithClass<ComponentProps<typeof ComboboxEmptyPrimitive>>,
) {
  return (
    <ComboboxEmptyPrimitive
      {...styledProps(
        props,
        "hidden w-full justify-center py-2 text-center text-sm text-muted-foreground data-empty:flex",
      )}
    />
  )
}

export {
  ComboboxPrimitive as Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxGroup,
  ComboboxGroupLabel,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
}
