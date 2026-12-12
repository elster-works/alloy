import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  AdminOidcConfig,
  OidcTokenAuthMethod,
  ReplaceAdminOidcConfigRequest,
} from "@/api/schema.gen"
import {
  createSavedForm,
  useAdminConfigMutation,
} from "@/components/routes/settings/admin-config-context"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { useSettingsSaveBar } from "@/components/routes/settings/settings-save-context"
import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { SettingRows } from "@/ui/components/setting-row"
import { ChevronDownIcon, InfoIcon } from "@/ui/icons"

import {
  CallbackUrlRow,
  TextRow,
  ToggleRow,
  TokenAuthMethodRow,
} from "./admin-oidc-fields"

/**
 * The redirect URI path identity providers register. The server keeps
 * answering it unversioned, so it must not change;
 * `AdminConfig.authBaseURL` documents it.
 */
const OIDC_CALLBACK_PATH = "/api/auth/oauth2/callback/oidc"

/** Text fields hold only a saved value; empty shows the default instead. */
const TEXT_FIELDS = [
  "displayName",
  "clientId",
  "issuerUrl",
  "authorizationUrl",
  "tokenUrl",
  "userInfoUrl",
  "uidClaim",
  "usernameClaim",
  "avatarClaim",
  "quotaClaim",
  "roleClaim",
] as const

type TextFieldKey = (typeof TEXT_FIELDS)[number]
type ToggleKey =
  | "enabled"
  | "allowSignUp"
  | "manageUsernames"
  | "pkce"
  | "fetchUserInfo"

type OidcDraft = { [Key in TextFieldKey]: string } & {
  [Key in ToggleKey]: boolean
} & {
  scopes: string
  tokenAuthMethod: OidcTokenAuthMethod
  clientSecret: string
  /** Drop the secret saved here, so the environment's applies again. */
  dropSecret: boolean
}

type SetDraftField = <K extends keyof OidcDraft>(
  key: K,
  value: OidcDraft[K],
) => void

/** A draft with every field blank; `draftFromConfig` fills it in. */
const EMPTY_DRAFT: OidcDraft = {
  displayName: "",
  clientId: "",
  issuerUrl: "",
  authorizationUrl: "",
  tokenUrl: "",
  userInfoUrl: "",
  uidClaim: "",
  usernameClaim: "",
  avatarClaim: "",
  quotaClaim: "",
  roleClaim: "",
  enabled: false,
  allowSignUp: false,
  manageUsernames: false,
  pkce: false,
  fetchUserInfo: false,
  scopes: "",
  tokenAuthMethod: "client_secret_post",
  clientSecret: "",
  dropSecret: false,
}

function textValue(value: string | undefined, defaultValue?: string): string {
  return value === undefined || value === defaultValue ? "" : value
}

function draftFromConfig(
  config: AdminOidcConfig,
  defaults: AdminOidcConfig,
): OidcDraft {
  const draft: OidcDraft = { ...EMPTY_DRAFT }
  for (const key of TEXT_FIELDS) {
    draft[key] = textValue(config[key], defaults[key])
  }
  const scopes = config.scopes.join(" ")
  draft.enabled = config.enabled
  draft.allowSignUp = config.allowSignUp
  draft.manageUsernames = config.manageUsernames
  draft.pkce = config.pkce
  draft.fetchUserInfo = config.fetchUserInfo
  draft.scopes = scopes === defaults.scopes.join(" ") ? "" : scopes
  draft.tokenAuthMethod = config.tokenAuthMethod
  return draft
}

function sameDraft(a: OidcDraft, b: OidcDraft): boolean {
  const other: { [key: string]: string | boolean } = b
  return Object.entries(a).every(([key, value]) => other[key] === value)
}

/**
 * The submitted provider. The operation lays it over the defaults, so a
 * field left empty (and so left out) falls back to its default.
 */
function patchFromDraft(draft: OidcDraft): ReplaceAdminOidcConfigRequest {
  const patch: ReplaceAdminOidcConfigRequest = {
    enabled: draft.enabled,
    allowSignUp: draft.allowSignUp,
    manageUsernames: draft.manageUsernames,
    pkce: draft.pkce,
    fetchUserInfo: draft.fetchUserInfo,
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
  const saved = () => draftFromConfig(props.config.oidc, defaults())
  const saveOidc = useAdminConfigMutation(
    (body: ReplaceAdminOidcConfigRequest) =>
      api.replaceAdminOidcConfig({ body }),
    { authConfigChanged: true },
  )
  const [advancedOpen, setAdvancedOpen] = createSignal(false)
  // Rebuilt from the saved provider whenever it changes; other saves (such as
  // the sign-in switches above) keep edits.
  const { form, saveForm } = createSavedForm<OidcDraft>(saved, {
    onSubmit: async (value, current) => {
      const updated = await saveOidc.mutateAsync(patchFromDraft(value))
      current.reset(draftFromConfig(updated.oidc, updated.defaults.oidc))
    },
  })
  const draft = () => form().values
  const setField: SetDraftField = (key, value) => form().setValue(key, value)

  useSettingsSaveBar(saveForm, {
    dirty: () => !sameDraft(draft(), saved()),
    saving: saveOidc.isPending,
  })

  return (
    <>
      <SettingsSubsection
        id="single-sign-on"
        title={t("Single sign-on")}
        hint={t(
          "OpenID Connect. Leave fields empty to use the placeholder defaults.",
        )}
      >
        <SettingRows>
          <ToggleRow
            title={t("Enabled")}
            checked={draft().enabled}
            onCheckedChange={(enabled) => setField("enabled", enabled)}
          />
          <ToggleRow
            title={t("Create accounts")}
            hint={t(
              "Create an account on first sign-in. When off, only linked accounts can sign in.",
            )}
            checked={draft().allowSignUp}
            onCheckedChange={(allowSignUp) =>
              setField("allowSignUp", allowSignUp)
            }
          />
          <ToggleRow
            title={t("Manage usernames")}
            hint={t(
              "Sync usernames from the provider on sign-in and lock local edits.",
            )}
            checked={draft().manageUsernames}
            onCheckedChange={(manageUsernames) =>
              setField("manageUsernames", manageUsernames)
            }
          />
          <FieldRow
            field="displayName"
            draft={draft()}
            defaults={defaults()}
            onChange={setField}
            title={t("Display name")}
            hint={t("Shown on the button as Continue with {name}.", {
              name: draft().displayName.trim() || defaults().displayName,
            })}
            maxlength={64}
          />
          <FieldRow
            field="issuerUrl"
            draft={draft()}
            defaults={defaults()}
            onChange={setField}
            title={t("Issuer URL")}
            hint={
              defaults().issuerUrl
                ? t(
                    "Set by ALLOY_OIDC_ISSUER_URL. Unset it to use manual endpoints instead.",
                  )
                : t("Provider issuer or discovery document URL.")
            }
            type="url"
            wide
          />
          <FieldRow
            field="clientId"
            draft={draft()}
            defaults={defaults()}
            onChange={setField}
            title={t("Client ID")}
            wide
          />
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
        hint={t(
          "Manual endpoints (only without discovery) and OIDC claim mappings.",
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
            <FieldRow
              field="authorizationUrl"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Authorization URL")}
              type="url"
              wide
            />
            <FieldRow
              field="tokenUrl"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Token URL")}
              type="url"
              wide
            />
            <FieldRow
              field="userInfoUrl"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("User info URL")}
              type="url"
              wide
            />
            <TextRow
              id="oidc-scopes"
              title={t("Scopes")}
              hint={t("Separate scopes with spaces.")}
              value={draft().scopes}
              placeholder={defaults().scopes.join(" ")}
              onChange={(scopes) => setField("scopes", scopes)}
            />
            <TokenAuthMethodRow
              id="oidc-token-auth"
              value={draft().tokenAuthMethod}
              onChange={(method) => setField("tokenAuthMethod", method)}
            />
            <ToggleRow
              title={t("PKCE")}
              hint={t("Proof Key for Code Exchange.")}
              checked={draft().pkce}
              onCheckedChange={(pkce) => setField("pkce", pkce)}
            />
            <ToggleRow
              title={t("Fetch user info")}
              hint={t("Also read claims from the user info endpoint.")}
              checked={draft().fetchUserInfo}
              onCheckedChange={(fetchUserInfo) =>
                setField("fetchUserInfo", fetchUserInfo)
              }
            />
            <FieldRow
              field="uidClaim"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("UID claim")}
              hint={t(
                "Provider account ID. Changing this breaks existing links.",
              )}
            />
            <FieldRow
              field="usernameClaim"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Username claim")}
              hint={t(
                "Username for new accounts, and synced on sign-in when managed.",
              )}
            />
            <FieldRow
              field="avatarClaim"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Avatar claim")}
              hint={t("Avatar URL imported if none is set.")}
            />
            <FieldRow
              field="quotaClaim"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Quota claim")}
              hint={t("Storage quota in GiB for new accounts.")}
            />
            <FieldRow
              field="roleClaim"
              draft={draft()}
              defaults={defaults()}
              onChange={setField}
              title={t("Role claim")}
              hint={t("Sets admin or user role on sign-in.")}
            />
          </SettingRows>
        </Show>
      </SettingsSubsection>
    </>
  )
}

/** One of the TEXT_FIELDS: the draft's value, with its default as placeholder. */
function FieldRow(props: {
  field: TextFieldKey
  draft: OidcDraft
  defaults: AdminOidcConfig
  onChange: SetDraftField
  title: string
  hint?: JSX.Element
  description?: JSX.Element
  type?: "url"
  wide?: boolean
  maxlength?: number
}) {
  return (
    <TextRow
      id={`oidc-${props.field}`}
      title={props.title}
      hint={props.hint}
      description={props.description}
      type={props.type}
      wide={props.wide}
      maxlength={props.maxlength}
      value={props.draft[props.field]}
      placeholder={props.defaults[props.field]}
      onChange={(value) => props.onChange(props.field, value)}
    />
  )
}

function callbackURL(authBaseURL: string): string {
  const base = authBaseURL.endsWith("/")
    ? authBaseURL.slice(0, -1)
    : authBaseURL
  return `${base}${OIDC_CALLBACK_PATH}`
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
        ? t("Set by ALLOY_OIDC_CLIENT_SECRET")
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
