import { createContext, useContext } from "solid-js"
import type { Accessor } from "solid-js"

/**
 * The title id a `SettingRow` gives the control in its slot. Apart from the
 * row so that a control (`Slider`, `Switch`) used outside settings doesn't
 * bring the row and its tooltip along.
 *
 * null outside a row's control slot; `undefined` would make the context
 * required. An accessor, because a row's `htmlFor` may change.
 */
export const SettingRowLabelContext = createContext<Accessor<
  string | null
> | null>(null)

/**
 * Id of the enclosing `SettingRow`'s title, for a control that has no name
 * of its own. Reads undefined outside a row's control slot and in rows that
 * bind the title with `for`.
 */
export function useSettingRowLabelId(): Accessor<string | undefined> {
  const labelId = useContext(SettingRowLabelContext)
  return () => labelId?.() ?? undefined
}
