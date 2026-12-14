import { createEffect, createSignal, For, Show } from "solid-js"

import { useSettingsSections } from "./settings-sections-context"

/**
 * Child entries for the active sidebar category: one per subsection of the open
 * panel, highlighting whichever is currently in view.
 */
export function SettingsSectionNav(props: {
  /** The panel's scrolling element. */
  scroller: HTMLDivElement | null
}) {
  const sections = useSettingsSections()
  const [activeId, setActiveId] = createSignal<string | null>(null)

  createEffect(
    () => ({ element: props.scroller, list: sections() }),
    ({ element, list }) => {
      if (!element || list.length < 2) {
        setActiveId(null)
        return
      }

      let frame = 0
      const update = () => {
        // Jump links pay off once at least a quarter of the panel overflows.
        if (element.scrollHeight <= element.clientHeight * 1.25) {
          setActiveId(null)
          return
        }
        // The last heading to pass the top quarter of the viewport is the
        // section being read. The final section is often too short to ever
        // reach that line, so hitting the bottom of the scroller selects it
        // outright.
        const line =
          element.getBoundingClientRect().top + element.clientHeight / 4
        const atBottom =
          element.scrollTop + element.clientHeight >= element.scrollHeight - 2
        const found = atBottom
          ? list[list.length - 1]
          : list.findLast(
              (section) => section.element.getBoundingClientRect().top <= line,
            )
        setActiveId((found ?? list[0]).id)
      }

      const schedule = () => {
        if (frame) return
        frame = requestAnimationFrame(() => {
          frame = 0
          update()
        })
      }

      update()
      element.addEventListener("scroll", schedule, { passive: true })
      // Async content growing an earlier section shifts every later heading
      // without a scroll event, so resizes feed the same recompute.
      const observer = new ResizeObserver(update)
      observer.observe(element)
      for (const section of list) observer.observe(section.element)
      return () => {
        element.removeEventListener("scroll", schedule)
        observer.disconnect()
        if (frame) cancelAnimationFrame(frame)
      }
    },
  )

  return (
    <Show when={activeId() !== null}>
      <div class="mt-1 ml-[1.375rem] flex flex-col">
        <For each={sections()}>
          {(section) => (
            <button
              type="button"
              onClick={() =>
                section.element.scrollIntoView({
                  behavior: "smooth",
                  block: "start",
                })
              }
              class={[
                "truncate border-l-2 py-2 pl-3 text-left text-sm transition-colors",
                section.id === activeId()
                  ? "border-accent text-foreground"
                  : "border-border text-foreground-dim hover:border-foreground-muted hover:text-foreground",
              ]}
            >
              {section.label}
            </button>
          )}
        </For>
      </div>
    </Show>
  )
}
