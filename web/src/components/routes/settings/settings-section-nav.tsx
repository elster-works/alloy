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

  // Several headings can share the last scroll position. Remember which
  // one was requested until the reader scrolls away from the bottom.
  let bottomTarget: string | null = null

  // Only move the panel viewport. scrollIntoView also scrolls the modal
  // itself, displacing the pinned header and the entire sidebar.
  function jumpTo(id: string, section: HTMLElement) {
    const viewport = props.scroller
    if (!viewport) return
    const offset =
      section.getBoundingClientRect().top - viewport.getBoundingClientRect().top
    const inset = Number.parseFloat(getComputedStyle(viewport).paddingTop)
    const top = viewport.scrollTop + offset - inset
    const maxTop = viewport.scrollHeight - viewport.clientHeight
    bottomTarget = top >= maxTop - 1 ? id : null
    if (bottomTarget && viewport.scrollTop >= maxTop - 1) setActiveId(id)
    viewport.scrollTo({
      top,
      behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches
        ? "instant"
        : "smooth",
    })
  }

  createEffect(
    () => ({ element: props.scroller, list: sections() }),
    ({ element, list }) => {
      if (!element || list.length < 2) {
        setActiveId(null)
        return
      }

      let frame = 0
      const update = () => {
        // Skip links when every section is already visible.
        if (element.scrollHeight <= element.clientHeight + 8) {
          setActiveId(null)
          return
        }
        const line =
          element.getBoundingClientRect().top +
          Number.parseFloat(getComputedStyle(element).paddingTop) +
          2
        const atBottom =
          element.scrollTop + element.clientHeight >= element.scrollHeight - 2
        const found = atBottom
          ? (list.find((section) => section.id === bottomTarget) ??
            list[list.length - 1])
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

      const clearTarget = () => {
        if (element.scrollTop + element.clientHeight < element.scrollHeight - 2)
          bottomTarget = null
      }
      update()
      element.addEventListener("scrollend", clearTarget)
      element.addEventListener("scroll", schedule, { passive: true })
      // Async content growing an earlier section shifts every later heading
      // without a scroll event, so resizes feed the same recompute.
      const observer = new ResizeObserver(update)
      observer.observe(element)
      for (const section of list) observer.observe(section.element)
      return () => {
        element.removeEventListener("scrollend", clearTarget)
        element.removeEventListener("scroll", schedule)
        observer.disconnect()
        if (frame) cancelAnimationFrame(frame)
      }
    },
  )

  return (
    <Show when={activeId() !== null}>
      <div
        data-settings-jumps
        class="border-border-strong my-1 ml-5 flex flex-col gap-0.5 border-l pl-2"
      >
        <For each={sections()}>
          {(section) => (
            <button
              type="button"
              onClick={() => jumpTo(section.id, section.element)}
              aria-current={section.id === activeId() ? "location" : undefined}
              class={[
                "focus-visible:ring-ring relative rounded-md px-3 py-1.5 text-left text-sm leading-5 font-medium transition-colors focus-visible:ring-2 focus-visible:outline-none focus-visible:ring-inset",
                section.id === activeId()
                  ? "bg-accent-soft text-foreground before:bg-accent before:absolute before:inset-y-1 before:-left-2.5 before:w-0.75 before:rounded-full"
                  : "text-foreground-dim hover:bg-surface-raised hover:text-foreground",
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
