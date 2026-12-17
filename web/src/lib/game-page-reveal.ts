import { createContext, useContext } from "solid-js"

/**
 * Shows the game page that waits under a clip permalink's viewer. The game
 * route provides it and the viewer calls it on close. Closing does not
 * always leave the clip's address: `history.back()` goes nowhere when the
 * only other entries are ahead, and the page must show all the same.
 *
 * null outside the game route; `undefined` would make the context required.
 */
export const GamePageRevealContext = createContext<(() => void) | null>(null)

/** Shows the waiting game page; does nothing outside the game route. */
export function useGamePageReveal(): () => void {
  const reveal = useContext(GamePageRevealContext)
  return () => reveal?.()
}
