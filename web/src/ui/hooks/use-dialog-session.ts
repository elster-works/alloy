import { createMemo, type Accessor } from "solid-js"

/** One opening of a dialog, from the click that opens it to the next one. */
export interface DialogSession {
  /**
   * Closes the dialog this opening belongs to. A request that finishes after
   * the dialog was closed and opened again does nothing to the new opening.
   */
  close: () => void
}

/**
 * The dialog's current opening, or undefined before the first. It stays
 * through the exit animation, so the content doesn't change on its way out.
 * Render the content under `<Show when={session()} keyed>`: every opening then
 * starts from a clean draft, one that interrupts the exit animation included.
 */
export function useDialogSession(
  open: Accessor<boolean>,
  onClose: () => void,
): Accessor<DialogSession | undefined> {
  let current: DialogSession | undefined
  return createMemo<DialogSession | undefined>((previous) => {
    if (!open()) return previous
    const session: DialogSession = {
      close: () => {
        if (current === session) onClose()
      },
    }
    current = session
    return session
  })
}
