import { Show } from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig } from "@/api/schema.gen"
import { LoginAppearancePreview } from "@/components/routes/admin-settings/login-appearance-preview"
import { AdminAccentSettings } from "@/components/routes/settings/admin-accent-settings"
import {
  createSavedForm,
  useAdminConfigMutation,
} from "@/components/routes/settings/admin-config-context"
import {
  SettingsSections,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import { useSettingsSaveBar } from "@/components/routes/settings/settings-save-context"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { Section, SectionContent } from "@/ui/components/section"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"

interface SplashTreatment {
  blurPx: number
  darkenOpacity: number
}

export function AppearanceSettingsContent(props: { config: AdminConfig }) {
  const splash = () => props.config.appearance.loginSplash
  const toggleSplash = useAdminConfigMutation(
    (enabled: boolean) =>
      api.updateAdminAppearanceConfig({ body: { loginSplash: { enabled } } }),
    { authConfigChanged: true },
  )
  const saveSplashTreatment = useAdminConfigMutation(
    (treatment: SplashTreatment) =>
      api.updateAdminAppearanceConfig({ body: { loginSplash: treatment } }),
    { authConfigChanged: true },
  )
  const treatmentPending = saveSplashTreatment.isPending
  // The enabled switch applies immediately; only the blur/darkening treatment
  // is deferred, so that's what goes through the unified save bar.
  const { form, saveForm } = createSavedForm<SplashTreatment>(
    () => ({ blurPx: splash().blurPx, darkenOpacity: splash().darkenOpacity }),
    {
      onSubmit: async (value, current) => {
        const updated = await saveSplashTreatment.mutateAsync(value)
        const { blurPx, darkenOpacity } = updated.appearance.loginSplash
        current.reset({ blurPx, darkenOpacity })
      },
    },
  )
  const treatment = (): SplashTreatment => ({
    blurPx: form().values.blurPx,
    darkenOpacity: form().values.darkenOpacity,
  })

  useSettingsSaveBar(saveForm, {
    dirty: () =>
      treatment().blurPx !== splash().blurPx ||
      treatment().darkenOpacity !== splash().darkenOpacity,
    saving: treatmentPending,
  })

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <AdminAccentSettings config={props.config} />
          <SettingsSubsection id="login-backdrop" title={t("Login backdrop")}>
            <SettingRows>
              <SettingRow title={t("Show the backdrop")}>
                <div class="flex flex-col items-end gap-1.5">
                  <Switch
                    checked={splash().enabled}
                    onCheckedChange={(next, details) => {
                      // The switch shows the saved value, which follows once
                      // the save lands.
                      details.cancel()
                      if (!toggleSplash.isPending()) toggleSplash.mutate(next)
                    }}
                    disabled={toggleSplash.isPending()}
                  />
                  <Show when={toggleSplash.error()}>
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
              controlsDisabled={treatmentPending()}
              onBlurPxChange={(value) => form().setValue("blurPx", value)}
              onDarkenOpacityChange={(value) =>
                form().setValue("darkenOpacity", value)
              }
            />
          </SettingsSubsection>
        </SettingsSections>
      </SectionContent>
    </Section>
  )
}
