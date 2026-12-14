import { createEffect, type Accessor } from "solid-js"

type Events<T> = T extends Window ? WindowEventMap : DocumentEventMap

/** Register once per owner, even when two owners share the same callback. */
export function useEventListener<
  T extends Window | Document,
  K extends keyof Events<T> & string,
>(
  target: T,
  type: K,
  handleEvent: (event: Event & Events<T>[K]) => void,
  options?: boolean | AddEventListenerOptions,
  enabled: Accessor<boolean> = () => true,
) {
  createEffect(enabled, (on) => {
    if (!on) return
    const listener = { handleEvent }
    target.addEventListener(type, listener, options)
    return () => target.removeEventListener(type, listener, options)
  })
}

/** Ask before a reload or tab close would discard work. */
export function useBeforeUnload(enabled: Accessor<boolean>) {
  useEventListener(
    window,
    "beforeunload",
    (event) => {
      event.preventDefault()
      // WebKit and older engines also need returnValue.
      event.returnValue = ""
    },
    undefined,
    enabled,
  )
}
