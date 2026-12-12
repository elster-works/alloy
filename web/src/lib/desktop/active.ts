import { currentUser } from "@/lib/session"

import { desktopBridge } from "./bridge"

/** Local data and recording controls are only for an active signed-in user. */
export function activeDesktop() {
  return currentUser()?.status === "active" ? desktopBridge() : null
}

export function desktopSettings() {
  const host = activeDesktop()
  return typeof host?.recording?.getSettings === "function" &&
    typeof host.recording.setSettings === "function"
    ? host
    : null
}

export function desktopLibrary() {
  const host = activeDesktop()
  return typeof host?.recording?.getLibrary === "function"
    ? host.recording
    : null
}
