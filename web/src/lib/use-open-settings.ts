import { useLocation, useNavigate } from "@solidjs/router"

import {
  SETTINGS_OVERVIEW,
  settingsOverPage,
  type SettingsPage,
} from "./settings-location"

/** Opens the responsive settings dialog over the current route. */
export function useOpenSettings(page: SettingsPage = SETTINGS_OVERVIEW) {
  const navigate = useNavigate()
  const location = useLocation()
  return () => navigate(...settingsOverPage(location, page))
}
