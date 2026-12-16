import type { JSX } from "@solidjs/web"
import { Errored, Loading, Show } from "solid-js"
import type { Component } from "solid-js"

import type { AdminConfig } from "@/api/schema.gen"
import { AdminUsersCard } from "@/components/admin/admin-users-card"
import { AppearanceSettingsContent } from "@/components/routes/settings/admin-appearance-settings"
import { AuthSettingsContent } from "@/components/routes/settings/admin-auth-settings"
import { useAdminConfigContext } from "@/components/routes/settings/admin-config-context"
import { GameIdentificationSettingsContent } from "@/components/routes/settings/admin-game-identification-settings"
import { TranscodingSettingsContent } from "@/components/routes/settings/admin-transcoding-settings"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { currentUser } from "@/lib/session"
import { Callout } from "@/ui/components/callout"
import { LoadingState } from "@/ui/components/loading-state"

import { UploadLimitsSettingsContent } from "./admin-upload-limits-settings"

export { AdminGamesCard as AdminGamesPanel } from "@/components/admin/admin-games-card"
export { AdminGroupsCard as AdminGroupsPanel } from "@/components/admin/admin-groups-card"
export { AdminWebhooksCard as AdminWebhooksPanel } from "@/components/admin/admin-webhooks-card"

function adminLoadErrorFallback(error: () => unknown) {
  return (
    <Callout tone="destructive">
      {errorMessage(error(), t("Couldn't load settings"))}
    </Callout>
  )
}

/**
 * Wraps a panel body that needs the loaded admin config, handling the load-error
 * and not-yet-loaded states so each panel stays focused on its own content.
 * The body is created once and follows a newer config through its prop, so a
 * background refetch never resets a form with unsaved edits.
 */
function withAdminConfig(
  Content: Component<{ config: AdminConfig }>,
): () => JSX.Element {
  return function AdminConfigPanel() {
    const context = useAdminConfigContext()
    return (
      <Errored fallback={adminLoadErrorFallback}>
        <Loading fallback={<LoadingState variant="panel" />}>
          <Content config={context.config()} />
        </Loading>
      </Errored>
    )
  }
}

export const AdminAppearancePanel = withAdminConfig(AppearanceSettingsContent)

export const AdminAuthPanel = withAdminConfig(AuthSettingsContent)

export const AdminUploadLimitsPanel = withAdminConfig(
  UploadLimitsSettingsContent,
)

export const AdminTranscodingPanel = withAdminConfig(TranscodingSettingsContent)

export const AdminGameSuggestionsPanel = withAdminConfig(
  GameIdentificationSettingsContent,
)

export function AdminUsersPanel() {
  return (
    <Show when={currentUser()?.id}>
      {(userId) => <AdminUsersCard currentUserId={userId()} />}
    </Show>
  )
}
