import { useNavigate } from "@solidjs/router"
import { createMemo, createSignal } from "solid-js"

import { ClipViewerDialog } from "@/components/clip/clip-viewer-dialog"
import { clipHref, gameHref } from "@/lib/app-paths"

// A shared link can have unrelated browser history. Close onto its game.
export function ClipPermalinkModal(props: { clipId: string; gameId: string }) {
  const navigate = useNavigate()
  // The dialog runs ahead of the route: it shows the next clip before the
  // permalink navigation lands, and closes before the route changes. A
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
