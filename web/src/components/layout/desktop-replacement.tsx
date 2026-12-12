import type { JSX } from "@solidjs/web"
import { createSignal, onSettled, Show } from "solid-js"

import { hasDesktopSlot } from "@/lib/desktop"
import { currentUser } from "@/lib/session"

interface ReplacementProps {
  name: "library" | "library-search"
  children: JSX.Element
}

/** Leave the web UI in place until the desktop has mounted its replacement. */
export function DesktopReplacement(
  props: ReplacementProps & { enabled?: boolean },
) {
  if (!hasDesktopSlot(props.name)) return props.children
  return (
    <Show
      when={props.enabled !== false && currentUser()?.status === "active"}
      fallback={props.children}
    >
      <MountPoint name={props.name}>{props.children}</MountPoint>
    </Show>
  )
}

function MountPoint(props: ReplacementProps) {
  const library = props.name === "library"
  const [mounted, setMounted] = createSignal<boolean>()
  let host: HTMLDivElement
  onSettled(() => {
    const sync = () => setMounted(host.hasAttribute("data-alloy-mounted"))
    const observer = new MutationObserver(sync)
    observer.observe(host, { attributeFilter: ["data-alloy-mounted"] })
    // Let the preload see the new host before starting a duplicate grid query.
    queueMicrotask(sync)
    return () => observer.disconnect()
  })

  return (
    <>
      <div
        ref={(element) => (host = element)}
        data-alloy-slot={props.name}
        hidden={!mounted()}
        id={library && mounted() ? "app-main" : undefined}
        role={library ? "main" : undefined}
        data-slot={library && mounted() ? "app-main" : undefined}
        class={
          library
            ? "min-h-0 min-w-0 overflow-hidden"
            : "min-w-0 justify-self-stretch md:col-start-2 md:mx-3"
        }
      />
      <Show when={mounted() === false}>{props.children}</Show>
    </>
  )
}
