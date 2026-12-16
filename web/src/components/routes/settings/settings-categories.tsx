import type { Accessor, Component } from "solid-js"
import { createMemo, createSignal, lazy, Show } from "solid-js"

import { ApiTokensCard } from "@/components/routes/settings/api-tokens-card"
import { ClipAnnouncementRow } from "@/components/routes/settings/clip-announcement-settings"
import { DangerZoneCard } from "@/components/routes/settings/danger-zone-card"
import { ClipDataCard } from "@/components/routes/settings/data-card"
import { ProfileCard } from "@/components/routes/settings/profile-card"
import { SecuritySettings } from "@/components/routes/settings/security-settings"
import { SessionsCard } from "@/components/routes/settings/sessions-card"
import {
  ChoiceRow,
  SettingsSections,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import {
  settingsSearchCategories,
  type SettingsCategoryId,
  type SettingsGroup,
  type SettingsSearchCategory,
} from "@/components/routes/settings/settings-search"
import { ThemeSettings } from "@/components/routes/settings/theme-settings"
import { StorageQuota } from "@/components/storage-quota"
import {
  getClientLocale,
  LOCALE_LABELS,
  setClientLocale,
  SUPPORTED_LOCALES,
  t,
  type Locale,
} from "@/i18n"
import { hasAnyPermission, hasPermission } from "@/lib/auth-access"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import { SettingRows } from "@/ui/components/setting-row"
import {
  DatabaseIcon,
  FilmIcon,
  Gamepad2Icon,
  GaugeIcon,
  KeyRoundIcon,
  LayersIcon,
  PaintbrushIcon,
  PaletteIcon,
  ShieldUserIcon,
  SparklesIcon,
  UserIcon,
  UsersIcon,
  WebhookIcon,
  type IconProps,
} from "@/ui/icons"

type SettingsIcon = Component<IconProps>

type SettingsPanelComponent = Component & {
  /** Fetches a lazy panel's code ahead of its first render. */
  preload?: () => Promise<unknown>
}

export interface SettingsCategory extends SettingsSearchCategory {
  icon: SettingsIcon
  Panel: SettingsPanelComponent
}

export const SETTINGS_GROUPS: { id: SettingsGroup; label: string }[] = [
  { id: "account", label: t("Personal") },
  { id: "admin", label: t("Administration") },
]

// The admin panels share one chunk. A lazy component renders straight away
// once its module has loaded, so a panel preloaded while idle opens without
// the loading fallback.
const loadAdminPanels = () =>
  import("@/components/routes/settings/admin-tab-content")

function adminPanel(name: keyof Awaited<ReturnType<typeof loadAdminPanels>>) {
  return lazy(loadAdminPanels, { export: name })
}

function ProfilePanel() {
  const user = currentUser
  return (
    // Keyed by user id, so another account's profile starts a fresh form,
    // while a refreshed session for the same user keeps the edits.
    <Show when={user()?.id} keyed>
      {(userId) => (
        <SettingsSections>
          <SettingsSubsection id="identity" title={t("Identity")} titleHidden>
            <ProfileCard
              userId={userId}
              initialUsername={user()?.username ?? ""}
              initialDisplayName={user()?.displayName ?? ""}
              image={user()?.image ?? ""}
              banner={user()?.banner ?? ""}
              usernameManaged={user()?.oidcManaged.username ?? false}
              providerName={publicConfig().oidc?.displayName ?? null}
            />
          </SettingsSubsection>
        </SettingsSections>
      )}
    </Show>
  )
}

function AccountPanel() {
  return (
    <SettingsSections>
      <AccountPreferences />
      <SecuritySettings />
      <SessionsCard />
      <ApiTokensCard />
      <SettingsSubsection id="danger-zone" title={t("Danger zone")}>
        <DangerZoneCard />
      </SettingsSubsection>
    </SettingsSections>
  )
}

function StoragePanel() {
  return (
    <SettingsSections>
      <SettingsSubsection id="storage" title={t("Storage")} titleHidden>
        <StorageQuota class="border-border bg-surface rounded-xl border p-5" />
      </SettingsSubsection>
      <SettingsSubsection id="clips" title={t("Clips")}>
        <ClipDataCard />
      </SettingsSubsection>
    </SettingsSections>
  )
}

function AppearancePanel() {
  return (
    <SettingsSections>
      <ThemeSettings />
    </SettingsSections>
  )
}

function AccountPreferences() {
  const [locale, setLocale] = createSignal<Locale>(getClientLocale())

  function changeLocale(nextLocale: Locale) {
    if (nextLocale === locale()) return
    setLocale(nextLocale)
    setClientLocale(nextLocale)
    window.location.reload()
  }

  return (
    <SettingsSubsection id="preferences" title={t("Preferences")}>
      <SettingRows>
        <ChoiceRow
          title={t("Language")}
          id="locale"
          triggerClass="w-40"
          stack={false}
          value={locale()}
          options={SUPPORTED_LOCALES}
          getOptionLabel={(option) => LOCALE_LABELS[option]}
          onChange={changeLocale}
        />
        <Show when={hasPermission("profile:write")}>
          <ClipAnnouncementRow />
        </Show>
      </SettingRows>
    </SettingsSubsection>
  )
}

const CATEGORY_PANELS = {
  profile: { icon: UserIcon, Panel: ProfilePanel },
  account: { icon: ShieldUserIcon, Panel: AccountPanel },
  appearance: { icon: PaletteIcon, Panel: AppearancePanel },
  storage: { icon: DatabaseIcon, Panel: StoragePanel },
  "admin/branding": {
    icon: PaintbrushIcon,
    Panel: adminPanel("AdminAppearancePanel"),
  },
  "admin/authentication": {
    icon: KeyRoundIcon,
    Panel: adminPanel("AdminAuthPanel"),
  },
  "admin/upload-limits": {
    icon: GaugeIcon,
    Panel: adminPanel("AdminUploadLimitsPanel"),
  },
  "admin/transcoding": {
    icon: FilmIcon,
    Panel: adminPanel("AdminTranscodingPanel"),
  },
  "admin/game-suggestions": {
    icon: SparklesIcon,
    Panel: adminPanel("AdminGameSuggestionsPanel"),
  },
  "admin/users": { icon: UsersIcon, Panel: adminPanel("AdminUsersPanel") },
  "admin/groups": { icon: LayersIcon, Panel: adminPanel("AdminGroupsPanel") },
  "admin/games": { icon: Gamepad2Icon, Panel: adminPanel("AdminGamesPanel") },
  "admin/webhooks": {
    icon: WebhookIcon,
    Panel: adminPanel("AdminWebhooksPanel"),
  },
} satisfies {
  [Id in SettingsCategoryId]: {
    icon: SettingsIcon
    Panel: SettingsPanelComponent
  }
}

const ALL_CATEGORIES: SettingsCategory[] = settingsSearchCategories().map(
  (category) => ({ ...category, ...CATEGORY_PANELS[category.id] }),
)

function canSeeCategory(id: SettingsCategoryId): boolean {
  switch (id) {
    case "profile":
    case "appearance":
      return hasPermission("profile:write")
    case "storage":
      return hasAnyPermission(["clips:read", "clips:upload_draft"])
    case "admin/users":
      return hasPermission("users:manage")
    case "admin/games":
      return hasPermission("games:manage")
    case "admin/groups":
    case "admin/branding":
    case "admin/authentication":
    case "admin/upload-limits":
    case "admin/transcoding":
    case "admin/game-suggestions":
    case "admin/webhooks":
      return hasPermission("instance:manage")
    default:
      return true
  }
}

/** Visible categories for the current user, in nav order. */
export function useSettingsCategories(): Accessor<SettingsCategory[]> {
  return createMemo(() =>
    ALL_CATEGORIES.filter((category) => canSeeCategory(category.id)),
  )
}
