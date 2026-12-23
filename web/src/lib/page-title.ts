import { createEffect } from "solid-js"

const SITE_NAME = "Funkbild"

/** What covers what: a clip opens over its page, and settings over both. */
const LAYERS = ["page", "clip", "settings"] as const

interface Title {
  layer: (typeof LAYERS)[number]
  text: string
}

const titles = new Set<Title>()
let scheduled = false

// Moving from one page to the next removes a title and adds another. Writing
// once afterwards keeps the bare site name from flashing in between.
function scheduleUpdate(): void {
  if (scheduled) return
  scheduled = true
  queueMicrotask(() => {
    scheduled = false
    let top: Title | undefined
    for (const title of titles) {
      if (!top || LAYERS.indexOf(title.layer) >= LAYERS.indexOf(top.layer)) {
        top = title
      }
    }
    // The server titles a clip permalink the same way (linkpreview.go).
    document.title = top ? `${top.text} | ${SITE_NAME}` : SITE_NAME
  })
}

/**
 * Names the document while the calling component is mounted: translated text,
 * or the name of what the page shows. Null (nothing to name yet, or an
 * overlay that is closed) leaves the title to the layer below, so closing a
 * clip or settings brings the page's title back.
 *
 *   usePageTitle(() => game().name)
 *   usePageTitle(() => (props.open ? clip().title : null), "clip")
 */
export function usePageTitle(
  text: () => string | null | undefined,
  layer: Title["layer"] = "page",
): void {
  createEffect(text, (current) => {
    if (!current) return
    const title = { layer, text: current }
    titles.add(title)
    scheduleUpdate()
    return () => {
      titles.delete(title)
      scheduleUpdate()
    }
  })
}
