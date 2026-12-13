// The isolated preload marks its own top-level document before web boot.
// These are layout hints only. Access to server data always uses the session.
const slots =
  typeof window !== "undefined" && window.top === window
    ? document.documentElement.getAttribute("data-alloy-desktop")?.split(/\s+/)
    : undefined

export const desktopWindow = slots !== undefined

export function hasDesktopSlot(
  name:
    | "window-controls"
    | "reconnect"
    | "recording"
    | "settings"
    | "library"
    | "library-search",
): boolean {
  return slots?.includes(name) ?? false
}
