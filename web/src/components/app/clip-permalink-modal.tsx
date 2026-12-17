import { useNavigate } from "@solidjs/router"
import { createMemo, createSignal } from "solid-js"

import { ClipViewerDialog } from "@/components/clip/clip-viewer-dialog"
import { clipHref, gameHref } from "@/lib/app-paths"
import { goBackInBrowserHistory } from "@/lib/browser-url"
import { useGamePageReveal } from "@/lib/game-page-reveal"

/**
 * The viewer dialog for a clip permalink. `gameId` is the route's game scope
 * (its slug): closing without history to go back to lands on that game.
 */
export function ClipPermalinkModal(props: { clipId: string; gameId: string }) {
  const navigate = useNavigate()
  const revealGamePage = useGamePageReveal()
  // The dialog runs ahead of the route: it shows the next clip before the
  // permalink navigation lands, and closes before the history entry pops. A
  // new `clipId` from the route takes over again.
  const [ahead, setAhead] = createSignal<{
    route: string
    id: string | null
  } | null>(null)
  const modalClipId = createMemo(() => {
    const current = ahead()
    return current && current.route === props.clipId ? current.id : props.clipId
  })

  const handleClose = () => {
    setAhead({ route: props.clipId, id: null })
    // Going back can go nowhere (history.length counts the entries ahead
    // too), and then the address stays on the clip with the viewer closed.
    revealGamePage()
    if (goBackInBrowserHistory()) return
    navigate(gameHref(props.gameId), { replace: true })
  }

  // Each entry moves to its own game's permalink instead of inheriting this
  // route's game scope.
  const handleNavigate = (clipId: string, gameSlug: string | null) => {
    setAhead({ route: props.clipId, id: clipId })
    navigate(clipHref(gameSlug, clipId), { replace: true })
  }

  return (
    <ClipViewerDialog
      clipId={modalClipId()}
      onClose={handleClose}
      onNavigate={handleNavigate}
    />
  )
}
