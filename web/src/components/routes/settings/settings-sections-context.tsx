import type { JSX } from "@solidjs/web"
import {
  createContext,
  createEffect,
  createMemo,
  createSignal,
  type Signal,
  useContext,
} from "solid-js"

interface SettingsSection {
  id: string
  label: string
  element: HTMLElement
}

const Sections = createContext<Signal<SettingsSection[]>>()

/** The sidebar follows the subsections rendered by the open panel. */
export function SettingsSectionsProvider(props: { children: JSX.Element }) {
  const sections = createSignal<SettingsSection[]>([])
  return <Sections value={sections}>{props.children}</Sections>
}

export function useSettingsSections() {
  const [sections] = useContext(Sections)
  // Lazy panels can mount out of order. Sort once per batch of changes.
  return createMemo(() =>
    sections().toSorted((a, b) =>
      a.element.compareDocumentPosition(b.element) &
      Node.DOCUMENT_POSITION_FOLLOWING
        ? -1
        : 1,
    ),
  )
}

/** Keep the mounted element and its current title in the jump list. */
export function useRegisterSettingsSection(props: {
  id: string
  title: string
}) {
  const [, setSections] = useContext(Sections)
  const [element, setElement] = createSignal<HTMLElement | null>(null, {
    ownedWrite: true,
  })
  createEffect(
    () => ({ id: props.id, label: props.title, element: element() }),
    ({ id, label, element }) => {
      if (!element || !label) return
      const section = { id, label, element }
      setSections((list) => [
        ...list.filter((entry) => entry.id !== id),
        section,
      ])
      return () =>
        setSections((list) => list.filter((entry) => entry !== section))
    },
  )
  return setElement
}
