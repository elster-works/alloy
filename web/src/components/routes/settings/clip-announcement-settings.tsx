import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { currentUser, setCurrentUser } from "@/lib/session"
import { SettingRow } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"

const CLIP_ANNOUNCEMENTS_ID = "clip-announcements-enabled"

/**
 * Author-side opt-out for instance webhooks. Applies immediately rather than
 * through the settings save bar, which exists for dirty-state text forms.
 */
export function ClipAnnouncementRow() {
  // The requested value while it saves, so a concurrent session revalidation
  // delivering the stale value can't revert the toggle; a failure falls back
  // to the session value.
  const [requested, setRequested] = createSignal<boolean | null>(null)
  const [saveError, setSaveError] = createSignal<string | null>(null)

  async function save(next: boolean) {
    if (requested() !== null) return
    setRequested(next)
    setSaveError(null)
    try {
      // The answer is the saved user; it replaces the session user.
      setCurrentUser(
        await api.updateMe({ body: { clipAnnouncementsEnabled: next } }),
      )
    } catch (cause) {
      setSaveError(errorMessage(cause, t("Couldn't save preference")))
    } finally {
      setRequested(null)
    }
  }

  return (
    <Show when={currentUser()}>
      {(user) => (
        <SettingRow
          title={t("Announce my clips")}
          description={t("Post your public clips to server webhooks.")}
          htmlFor={CLIP_ANNOUNCEMENTS_ID}
          footer={
            saveError() ? (
              <span role="alert" class="text-destructive block">
                {saveError()}
              </span>
            ) : undefined
          }
        >
          <Switch
            id={CLIP_ANNOUNCEMENTS_ID}
            checked={requested() ?? user().clipAnnouncementsEnabled}
            disabled={requested() !== null}
            onCheckedChange={(next) => void save(next)}
          />
        </SettingRow>
      )}
    </Show>
  )
}
