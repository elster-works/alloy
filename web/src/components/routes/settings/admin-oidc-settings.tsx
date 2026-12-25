import { createSignal, For, Show } from "solid-js"

import { api, apiUrl } from "@/api/client"
import type {
  AdminConfig,
  AdminOidcConfig,
  OidcTokenAuthMethod,
  ReplaceAdminOidcConfigRequest,
} from "@/api/schema.gen"
import { createAdminForm } from "@/components/routes/settings/admin-config-context"
import {
  ChoiceRow,
  SettingsSubsection,
  ToggleRow,
} from "@/components/routes/settings/settings-panel"
import { message, t } from "@/i18n"
import { hasPermission } from "@/lib/auth-access"
import { fieldValues } from "@/lib/field-values"
import { codePointLength } from "@/lib/text-length"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { SettingRows } from "@/ui/components/setting-row"
import { ChevronDownIcon, InfoIcon } from "@/ui/icons"

import { CallbackUrlRow, TextRow } from "./admin-oidc-fields"

const DISPLAY_NAME_MAX_LENGTH = 64
const TOKEN_AUTH_METHODS = [
  "client_secret_post",
  "client_secret_basic",
] as const satisfies readonly OidcTokenAuthMethod[]

const TOGGLES = [
  "enabled",
  "allowSignUp",
  "manageUsernames",
  "manageGroups",
  "manageQuotas",
  "pkce",
  "fetchUserInfo",
] as const
const ENDPOINTS = [
  ["authorizationUrl", message("Authorization URL")],
  ["tokenUrl", message("Token URL")],
  ["userInfoUrl", message("User info URL")],
] as const
const CLAIMS = [
  [
    "uidClaim",
    message("UID claim"),
    message("Provider account ID. Changing this breaks existing links."),
  ],
  [
    "usernameClaim",
    message("Username claim"),
    message("Username for new accounts, and synced on sign-in when managed."),
  ],
  [
    "avatarClaim",
    message("Avatar claim"),
    message("Avatar URL imported if none is set."),
  ],
  [
    "quotaClaim",
    message("Quota claim"),
    message('Per-user storage quota override in GiB, or "unlimited".'),
  ],
  [
    "groupsClaim",
    message("Groups claim"),
    message("Matches permission group slugs or OIDC claim values on sign-in."),
  ],
] as const

/** Blank inputs show defaults. Only explicit overrides are submitted. */
const TEXT_FIELDS = [
  "displayName",
  "clientId",
  "issuerUrl",
  ...ENDPOINTS.map(([key]) => key),
  ...CLAIMS.map(([key]) => key),
] as const

type ToggleKey = (typeof TOGGLES)[number]
type TextFieldKey = (typeof TEXT_FIELDS)[number]
type OidcDraft = Pick<AdminOidcConfig, ToggleKey | "tokenAuthMethod"> &
  Record<TextFieldKey, string> & {
    scopes: string
    clientSecret: string
    /** Drop the secret saved here, so the environment's applies again. */
    dropSecret: boolean
  }

type SetDraftField = <K extends keyof OidcDraft>(
  key: K,
  value: OidcDraft[K],
) => void

function textValue(value: string | undefined, defaultValue?: string): string {
  return value === undefined || value === defaultValue ? "" : value
}

function draftFromConfig(
  config: AdminOidcConfig,
  defaults: AdminOidcConfig,
): OidcDraft {
  return {
    ...fieldValues(TEXT_FIELDS, (key) => textValue(config[key], defaults[key])),
    ...fieldValues(TOGGLES, (key) => config[key]),
    scopes: textValue(config.scopes.join(" "), defaults.scopes.join(" ")),
    tokenAuthMethod: config.tokenAuthMethod,
    clientSecret: "",
    dropSecret: false,
  }
}

/**
 * The submitted provider. The operation lays it over the defaults, so a
 * field left empty (and so left out) falls back to its default.
 */
function patchFromDraft(draft: OidcDraft): ReplaceAdminOidcConfigRequest {
  const patch: ReplaceAdminOidcConfigRequest = {
    ...fieldValues(TOGGLES, (key) => draft[key]),
    tokenAuthMethod: draft.tokenAuthMethod,
  }
  for (const key of TEXT_FIELDS) {
    const value = draft[key].trim()
    if (value) patch[key] = value
  }
  const scopes = draft.scopes.trim().split(/\s+/).filter(Boolean)
  if (scopes.length > 0) patch.scopes = scopes
  const secret = draft.clientSecret.trim()
  if (secret) patch.clientSecret = secret
  else if (draft.dropSecret) patch.clientSecret = null
  return patch
}

export function OidcSettings(props: { config: AdminConfig }) {
  const defaults = () => props.config.defaults.oidc
  const [advancedOpen, setAdvancedOpen] = createSignal(false)
  const { values: draft, setValue: setField } = createAdminForm({
    draft: (config) => draftFromConfig(config.oidc, config.defaults.oidc),
    validate: (value) =>
      codePointLength(value.displayName) > DISPLAY_NAME_MAX_LENGTH
        ? t("Fix the invalid settings before saving.")
        : null,
    save: (value) =>
      api.replaceAdminOidcConfig({ body: patchFromDraft(value) }),
    authConfigChanged: true,
  })

  const toggle = (name: ToggleKey) => ({
    checked: draft()[name],
    onCheckedChange: (checked: boolean) => setField(name, checked),
  })
  const textField = (name: TextFieldKey) => ({
    id: `oidc-${name}`,
    value: draft()[name],
    placeholder: defaults()[name],
    onChange: (value: string) => setField(name, value),
  })

  return (
    <>
      <SettingsSubsection
        id="single-sign-on"
        title={t("Single sign-on")}
        description={t(
          "OpenID Connect. Leave fields empty to use the placeholder defaults.",
        )}
      >
        {/* The provider decides who signs in and with which groups, so the
            server only takes changes from a full admin. */}
        <Show when={!hasPermission("users:manage")}>
          <Callout tone="info">
            <InfoIcon />
            {t(
              "You can view these settings, but changing single sign-on also needs the Manage users permission.",
            )}
          </Callout>
        </Show>
        <SettingRows>
          <ToggleRow title={t("Enabled")} {...toggle("enabled")} />
          <ToggleRow
            title={t("Create accounts")}
            description={t(
              "Create an account on first sign-in. When off, only linked accounts can sign in.",
            )}
            {...toggle("allowSignUp")}
          />
          <ToggleRow
            title={t("Manage usernames")}
            description={t(
              "Sync usernames from the provider on sign-in and lock local edits.",
            )}
            {...toggle("manageUsernames")}
          />
          <ToggleRow
            title={t("Manage groups")}
            description={t(
              "Set linked users' permission groups from the groups claim on every sign-in. A claim that names no group leaves them in the default groups.",
            )}
            {...toggle("manageGroups")}
          />
          <ToggleRow
            title={t("Manage quotas")}
            description={t(
              "Sync linked users' per-user storage quota override from the quota claim on every sign-in. Omitting the claim falls back to their permission groups.",
            )}
            {...toggle("manageQuotas")}
          />
          <TextRow
            {...textField("displayName")}
            title={t("Display name")}
            hint={t("Shown on the button as Continue with {name}.", {
              name: draft().displayName.trim() || defaults().displayName,
            })}
            maxCharacters={DISPLAY_NAME_MAX_LENGTH}
          />
          <TextRow
            {...textField("issuerUrl")}
            title={t("Issuer URL")}
            hint={
              defaults().issuerUrl
                ? t(
                    "Set by FUNKBILD_OIDC_ISSUER_URL. Unset it to use manual endpoints instead.",
                  )
                : t(
                    "Provider issuer or discovery document URL. Changing the issuer breaks existing links.",
                  )
            }
            type="url"
            wide
          />
          <TextRow {...textField("clientId")} title={t("Client ID")} wide />
          <ClientSecretRow
            config={props.config.oidc}
            defaults={defaults()}
            draft={draft()}
            onChange={setField}
          />
          <CallbackUrlRow
            id="oidc-callback-url"
            value={callbackURL(props.config.authBaseURL)}
          />
        </SettingRows>
      </SettingsSubsection>

      <SettingsSubsection
        id="single-sign-on-advanced"
        title={t("Advanced")}
        description={t(
          "Manual endpoints for OpenID Connect providers without discovery, and claim mappings.",
        )}
        action={
          <Button
            type="button"
            variant="secondary"
            aria-expanded={advancedOpen() ? "true" : "false"}
            onClick={() => setAdvancedOpen(!advancedOpen())}
          >
            {advancedOpen() ? t("Hide") : t("Show")}
            <ChevronDownIcon
              class={
                advancedOpen()
                  ? "rotate-180 transition-transform"
                  : "transition-transform"
              }
            />
          </Button>
        }
      >
        <Show when={advancedOpen()}>
          <SettingRows>
            <For each={ENDPOINTS}>
              {([key, label]) => (
                <TextRow {...textField(key)} title={t(label)} type="url" wide />
              )}
            </For>
            <TextRow
              id="oidc-scopes"
              title={t("Scopes")}
              hint={t("Separate scopes with spaces. openid is required.")}
              value={draft().scopes}
              placeholder={defaults().scopes.join(" ")}
              onChange={(scopes) => setField("scopes", scopes)}
            />
            <ChoiceRow
              title={t("Token auth method")}
              id="oidc-token-auth"
              triggerClass="w-full @lg:w-56"
              value={draft().tokenAuthMethod}
              options={TOKEN_AUTH_METHODS}
              getOptionLabel={(method) =>
                method === "client_secret_basic"
                  ? t("Client secret basic")
                  : t("Client secret post")
              }
              onChange={(method) => setField("tokenAuthMethod", method)}
            />
            <ToggleRow
              title={t("PKCE")}
              hint={t("Proof Key for Code Exchange.")}
              {...toggle("pkce")}
            />
            <ToggleRow
              title={t("Fetch user info")}
              hint={t("Also read claims from the user info endpoint.")}
              {...toggle("fetchUserInfo")}
            />
            <For each={CLAIMS}>
              {([key, label, hint]) => (
                <TextRow {...textField(key)} title={t(label)} hint={t(hint)} />
              )}
            </For>
          </SettingRows>
        </Show>
      </SettingsSubsection>
    </>
  )
}

function callbackURL(authBaseURL: string): string {
  return new URL(
    apiUrl("handleOAuthCallback", { path: { provider: "oidc" } }),
    authBaseURL,
  ).href
}

function secretAvailable(
  config: AdminOidcConfig,
  defaults: AdminOidcConfig,
  draft: OidcDraft,
): boolean {
  if (draft.clientSecret.trim()) return true
  if (draft.dropSecret) return defaults.clientSecretSource !== null
  return config.clientSecretSource !== null
}

function ClientSecretRow(props: {
  config: AdminOidcConfig
  defaults: AdminOidcConfig
  draft: OidcDraft
  onChange: SetDraftField
}) {
  const savedHere = () =>
    props.config.clientSecretSource === "settings" && !props.draft.dropSecret
  const fromEnvironment = () =>
    props.config.clientSecretSource === "environment" ||
    (props.draft.dropSecret &&
      props.defaults.clientSecretSource === "environment")
  const placeholder = () =>
    savedHere()
      ? t("Unchanged")
      : fromEnvironment()
        ? t("Set by FUNKBILD_OIDC_CLIENT_SECRET")
        : t("Not set")

  return (
    <TextRow
      id="oidc-client-secret"
      title={t("Client secret")}
      description={
        savedHere() ? (
          <button
            type="button"
            class="text-foreground-dim hover:text-foreground underline underline-offset-2"
            onClick={() => {
              props.onChange("clientSecret", "")
              props.onChange("dropSecret", true)
            }}
          >
            {props.defaults.clientSecretSource === "environment"
              ? t("Use the secret from the environment")
              : t("Remove the saved secret")}
          </button>
        ) : undefined
      }
      footer={
        <Show
          when={
            props.draft.enabled &&
            !secretAvailable(props.config, props.defaults, props.draft)
          }
        >
          <Callout tone="info" class="text-xs">
            <InfoIcon />
            <span>
              {t("Sign-in stays off until the provider has a client secret.")}
            </span>
          </Callout>
        </Show>
      }
      type="password"
      autocomplete="new-password"
      value={props.draft.clientSecret}
      placeholder={placeholder()}
      onChange={(secret) => props.onChange("clientSecret", secret)}
      wide
    />
  )
}
