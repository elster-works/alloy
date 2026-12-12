import { useLocation } from "@solidjs/router"
import { createMemo, type Accessor } from "solid-js"

interface NavFlags {
  isScreenshots: boolean
  isHome: boolean
  isGames: boolean
  isLibrary: boolean
  isLocal: boolean
}

/**
 * Active-section flags for the primary nav, derived from the current path.
 * Shared by the desktop rail and the mobile bar so both highlight in sync.
 */
export function useNavFlags(): Accessor<NavFlags> {
  const location = useLocation()
  return createMemo(
    () => {
      const pathname = location.pathname
      return {
        isScreenshots: pathname === "/screenshots",
        // A settings address shows the home feed under the dialog.
        isHome:
          pathname === "/" ||
          pathname === "/settings" ||
          pathname.startsWith("/settings/"),
        isGames: pathname === "/games" || pathname.startsWith("/games/"),
        isLibrary:
          pathname === "/library" || pathname.startsWith("/library/clips/"),
        isLocal: /^\/captures\/?$/i.test(pathname),
      }
    },
    {
      equals: (a, b) =>
        a.isScreenshots === b.isScreenshots &&
        a.isHome === b.isHome &&
        a.isGames === b.isGames &&
        a.isLibrary === b.isLibrary &&
        a.isLocal === b.isLocal,
    },
  )
}
