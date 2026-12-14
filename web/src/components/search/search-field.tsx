import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import { t } from "@/i18n"
import { Kbd } from "@/ui/components/kbd"
import { useEventListener } from "@/ui/hooks/use-event-listener"
import { SearchIcon, XIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { appSearch as search } from "./app-search"

export function SearchField(props: {
  listboxId: string | undefined
  activeId: string | undefined
  showPopover: boolean
  onKeyDown: (event: KeyboardEvent) => void
  children: JSX.Element
}) {
  let wrapper: HTMLDivElement | undefined
  const [expanded, setExpanded] = createSignal(false)
  let input: HTMLInputElement | undefined

  useEventListener(window, "keydown", (event) => {
    if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "k") {
      return
    }
    event.preventDefault()
    input?.focus()
    input?.select()
  })

  const collapse = () => {
    setExpanded(false)
    search.setOpen(false)
  }

  useEventListener(
    document,
    "pointerdown",
    (event) => {
      if (!(event.target instanceof Node) || wrapper?.contains(event.target))
        return
      // Blur also collapses the input.
      if (document.activeElement === input) input?.blur()
      else collapse()
    },
    true,
    () => expanded() || props.showPopover,
  )

  return (
    <div
      ref={(el) => (wrapper = el)}
      data-slot="app-header-search"
      onKeyDown={props.onKeyDown}
      data-expanded={expanded() ? "true" : undefined}
      class={cn(
        "relative w-full min-w-0 justify-self-stretch",
        // Centred on the window between two equal tracks. Equal margins keep
        // it off the neighbours without moving its centre.
        "md:col-start-2 md:mx-3 md:w-auto",
        "max-sm:data-[expanded=true]:z-30",
      )}
    >
      <div class="group/search relative flex h-11 w-full items-center md:h-9">
        <span
          aria-hidden="true"
          class={cn(
            "pointer-events-none absolute top-1/2 left-3 z-10 -translate-y-1/2 md:left-3",
            // Leading icon picks up the accent colour while the input is
            // focused — another visual cue the field is active. On mobile the
            // input sits on a transparent surface, so lift the resting glyph a
            // step brighter to stay legible against the dark header.
            "text-foreground-dim max-md:text-foreground-muted [&_svg]:size-5 md:[&_svg]:size-4",
            "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            "group-focus-within/search:text-accent",
          )}
        >
          <SearchIcon />
        </span>
        <input
          ref={(el) => (input = el)}
          data-slot="app-header-search-input"
          placeholder={t("Search...")}
          value={search.query()}
          aria-label={t("Search")}
          role="combobox"
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-expanded={props.showPopover ? "true" : "false"}
          aria-controls={props.listboxId}
          aria-activedescendant={props.activeId}
          autocomplete="off"
          spellcheck={false}
          onInput={(event) => search.setQuery(event.currentTarget.value)}
          onBlur={(event) => {
            const nextTarget = event.relatedTarget
            if (
              !(nextTarget instanceof Node) ||
              !wrapper?.contains(nextTarget)
            ) {
              collapse()
            }
          }}
          onFocus={() => {
            setExpanded(true)
            if (search.query().trim()) search.setOpen(true)
          }}
          class={cn(
            "h-full w-full min-w-0 rounded-lg border border-border bg-surface pr-12 pl-10 md:pr-11 md:pl-9",
            "hover:border-border-strong hover:bg-surface-raised",
            "max-md:border-transparent",
            "text-base text-foreground placeholder:text-foreground-faint max-md:placeholder:text-foreground-muted md:text-sm",
            "transition-[border-color,background-color,box-shadow,border-radius] duration-[var(--duration-fast)] ease-[var(--ease-out)]",
            "outline-none",
            "focus:border-accent focus:bg-surface-raised",
            "focus:shadow-[0_0_0_3px_var(--accent-soft)]",
          )}
        />
        <Show
          when={search.query().length > 0}
          fallback={
            <Kbd class="absolute top-1/2 right-2 hidden -translate-y-1/2 sm:inline-flex">
              {isMacPlatform() ? "⌘K" : t("Ctrl K")}
            </Kbd>
          }
        >
          <button
            type="button"
            aria-label={t("Clear search")}
            onPointerDown={(event) => {
              event.preventDefault()
              event.stopPropagation()
            }}
            onClick={(event) => {
              event.stopPropagation()
              const focused = document.activeElement === input
              search.clear()
              if (focused) input?.focus()
            }}
            class={cn(
              "absolute top-1/2 right-1.5 -translate-y-1/2",
              "grid size-8 place-items-center rounded-sm md:size-6",
              // Brand-blue-aware hover: soft fill from the accent family
              // instead of the off-white the native browser X paints.
              "text-foreground-faint",
              "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
              "hover:text-accent",
              "focus-visible:bg-accent-soft focus-visible:text-accent",
              "focus-visible:ring-2 focus-visible:ring-accent-border focus-visible:outline-none",
              "[&_svg]:size-4 md:[&_svg]:size-3",
            )}
          >
            <XIcon />
          </button>
        </Show>
      </div>
      {props.children}
    </div>
  )
}

function isMacPlatform() {
  return /mac|iphone|ipad|ipod/i.test(globalThis.navigator?.platform ?? "")
}
