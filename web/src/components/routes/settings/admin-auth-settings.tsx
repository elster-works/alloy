import { For, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  UpdateAdminAuthConfigRequest,
} from "@/api/schema.gen"
import { useAdminConfigMutation } from "@/components/routes/settings/admin-config-context"
import {
  SettingsSections,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { Callout } from "@/ui/components/callout"
import { Section, SectionContent } from "@/ui/components/section"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import { CircleAlertIcon, InfoIcon } from "@/ui/icons"

import { OidcSettings } from "./admin-oidc-settings"

type AuthToggleKey = keyof UpdateAdminAuthConfigRequest

const AUTH_TOGGLES: {
  key: AuthToggleKey
  label: string
  hint?: string
}[] = [
  {
    key: "openRegistrations",
    label: t("Open registrations"),
    hint: t(
      "Passkey sign-up only. Single sign-on has its own Create accounts setting.",
    ),
  },
  {
    key: "passkeyEnabled",
    label: t("Passkeys"),
  },
  {
    key: "requireAuthToBrowse",
    label: t("Require sign-in to browse"),
  },
]

export function AuthSettingsContent(props: { config: AdminConfig }) {
  const toggle = useAdminConfigMutation(
    (change: { key: AuthToggleKey; enabled: boolean }) => {
      const body: UpdateAdminAuthConfigRequest = {}
      body[change.key] = change.enabled
      return api.updateAdminAuthConfig({ body })
    },
    { authConfigChanged: true },
  )
  const pendingToggle = () =>
    toggle.isPending() ? (toggle.variables()?.key ?? null) : null

  function setToggle(key: AuthToggleKey, enabled: boolean) {
    if (!toggle.isPending()) toggle.mutate({ key, enabled })
  }

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <SettingsSubsection id="sign-in" title={t("Sign-in")}>
            <SettingRows>
              <For each={AUTH_TOGGLES}>
                {(item) => (
                  <SettingRow title={item.label} hint={item.hint}>
                    <Switch
                      checked={props.config[item.key]}
                      onCheckedChange={(enabled, details) => {
                        // The switch shows the saved value, which follows
                        // once the save lands.
                        details.cancel()
                        setToggle(item.key, enabled)
                      }}
                      disabled={pendingToggle() === item.key}
                    />
                  </SettingRow>
                )}
              </For>
            </SettingRows>
            <SignUpNotice config={props.config} />
            <Show when={toggle.error()}>
              {(error) => (
                <Callout tone="destructive" class="mt-3 text-xs">
                  <CircleAlertIcon />
                  <span>
                    {errorMessage(error(), t("Couldn't update authentication"))}
                  </span>
                </Callout>
              )}
            </Show>
          </SettingsSubsection>

          <OidcSettings config={props.config} />
        </SettingsSections>
      </SectionContent>
    </Section>
  )
}

/**
 * Open registrations does not close single sign-on sign-up, so say so while
 * the provider still creates accounts.
 */
function SignUpNotice(props: { config: AdminConfig }) {
  return (
    <Show
      when={
        !props.config.openRegistrations &&
        props.config.oidc.enabled &&
        props.config.oidc.allowSignUp
      }
    >
      <Callout tone="info" class="mt-3 text-xs">
        <InfoIcon />
        <span>
          {t(
            "{provider} still creates accounts on first sign-in. Disable Create accounts below to stop it.",
            { provider: props.config.oidc.displayName },
          )}
        </span>
      </Callout>
    </Show>
  )
}
