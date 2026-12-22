import { Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig } from "@/api/schema.gen"
import { LoginAppearancePreview } from "@/components/routes/admin-settings/login-appearance-preview"
import {
  createAdminForm,
  useAdminToggle,
} from "@/components/routes/settings/admin-config-context"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"

export function AppearanceSettingsContent(props: { config: AdminConfig }) {
  const splash = () => props.config.appearance.loginSplash
  const { toggle, pending, error } = useAdminToggle((enabled: boolean) =>
    api.updateAdminAppearanceConfig({ body: { loginSplash: { enabled } } }),
  )
  // The enabled switch applies immediately. Only the treatment is deferred.
  const {
    values: treatment,
    setValue,
    saving,
  } = createAdminForm({
    draft: (config) => {
      const { blurPx, darkenOpacity } = config.appearance.loginSplash
      return { blurPx, darkenOpacity }
    },
    save: (loginSplash) =>
      api.updateAdminAppearanceConfig({ body: { loginSplash } }),
    authConfigChanged: true,
  })

  return (
    <SettingsSubsection id="login-backdrop" title={t("Login backdrop")}>
      <SettingRows>
        <SettingRow
          title={t("Show public clips")}
          description={t(
            "A moving wall of public clips replaces the Funkbild scene.",
          )}
        >
          <div class="flex flex-col items-end gap-1.5">
            <Switch
              checked={splash().enabled}
              onCheckedChange={(next, details) => {
                // The switch shows the saved value, which follows once
                // the save lands.
                details.cancel()
                void toggle(next)
              }}
              disabled={pending() !== undefined}
            />
            <Show when={error()}>
              {(error) => (
                <span
                  role="alert"
                  class="text-destructive max-w-48 text-right text-xs"
                >
                  {errorMessage(error(), t("Couldn't update backdrop"))}
                </span>
              )}
            </Show>
          </div>
        </SettingRow>
      </SettingRows>

      <LoginAppearancePreview
        config={props.config}
        splash={{ ...splash(), ...treatment() }}
        blurPx={treatment().blurPx}
        darkenOpacity={treatment().darkenOpacity}
        controlsDisabled={saving() || !splash().enabled}
        onBlurPxChange={(value) => setValue("blurPx", value)}
        onDarkenOpacityChange={(value) => setValue("darkenOpacity", value)}
      />
    </SettingsSubsection>
  )
}
