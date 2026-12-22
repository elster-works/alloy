import { api } from "@/api/client"
import {
  deleteCustomTheme,
  saveCustomTheme,
  setCustomThemes,
} from "@/ui/lib/theme"
import {
  accountThemeInput,
  customThemeFromAccount,
  type CustomTheme,
} from "@/ui/lib/theme-custom"

import { clientLogger } from "./client-log"
import { currentUser } from "./session"

/**
 * Custom themes belong to the account. The theme engine keeps the browser's
 * copy, which changes only once the server has the change, so a failed save
 * never looks saved.
 */

// Moves on before and after every change made here: a list read that overlaps
// one may predate it and would bring back a deleted theme or undo an edit.
let revision = 0

export async function loadAccountThemes(): Promise<void> {
  const owner = currentUser()?.id
  const started = revision
  let themes
  try {
    themes = await api.listMyThemes()
  } catch (cause) {
    clientLogger.warn("[theme] Couldn't load custom themes.", cause)
    return
  }
  if (started !== revision || owner !== currentUser()?.id) return
  setCustomThemes(themes.items.map(customThemeFromAccount))
}

/** Saves a new or edited theme, then shows it. Throws when the save fails. */
export async function saveAccountTheme(
  theme: CustomTheme,
): Promise<CustomTheme> {
  const owner = currentUser()?.id
  revision += 1
  try {
    const data = await api.saveMyTheme({
      path: { themeId: theme.id },
      body: accountThemeInput(theme),
    })
    const saved = customThemeFromAccount(data)
    if (owner === currentUser()?.id) saveCustomTheme(saved)
    return saved
  } finally {
    revision += 1
  }
}

/** Deletes the theme; modes that used it go back to Funkbild. */
export async function deleteAccountTheme(id: string): Promise<void> {
  const owner = currentUser()?.id
  revision += 1
  try {
    await api.deleteMyTheme({ path: { themeId: id } })
    if (owner === currentUser()?.id) deleteCustomTheme(id)
  } finally {
    revision += 1
  }
}
