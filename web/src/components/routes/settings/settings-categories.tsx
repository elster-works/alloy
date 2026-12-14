import type { Accessor, Component } from "solid-js"
import { createMemo, createSignal, lazy, Show } from "solid-js"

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
import { isAdmin } from "@/lib/auth-access"
import { hasDesktopSlot } from "@/lib/desktop"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import { SettingRows } from "@/ui/components/setting-row"
import {
  DatabaseIcon,
  FilmIcon,
  Gamepad2Icon,
  GaugeIcon,
  KeyRoundIcon,
  MonitorIcon,
  PaintbrushIcon,
  PaletteIcon,
  Settings2Icon,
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
  { id: "account", label: t("Settings") },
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
      <SecuritySettings />
      <SessionsCard />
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
        <StorageQuota class="py-0" />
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

function GeneralPanel() {
  const [locale, setLocale] = createSignal<Locale>(getClientLocale())

  function changeLocale(nextLocale: Locale) {
    if (nextLocale === locale()) return
    setLocale(nextLocale)
    setClientLocale(nextLocale)
    window.location.reload()
  }

  return (
    <SettingsSections>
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
          <ClipAnnouncementRow />
        </SettingRows>
      </SettingsSubsection>
    </SettingsSections>
  )
}

const CATEGORY_PANELS = {
  profile: { icon: UserIcon, Panel: ProfilePanel },
  account: { icon: ShieldUserIcon, Panel: AccountPanel },
  appearance: { icon: PaletteIcon, Panel: AppearancePanel },
  general: { icon: Settings2Icon, Panel: GeneralPanel },
  storage: { icon: DatabaseIcon, Panel: StoragePanel },
  desktop: {
    icon: MonitorIcon,
    Panel: () => <div data-alloy-slot="settings" />,
  },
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

/** Visible categories for the current user, in nav order. */
export function useSettingsCategories(): Accessor<SettingsCategory[]> {
  return createMemo(() => {
    const admin = isAdmin()
    const desktop =
      hasDesktopSlot("settings") && currentUser()?.status === "active"
    return ALL_CATEGORIES.filter((category) =>
      category.id === "desktop" ? desktop : category.group !== "admin" || admin,
    )
  })
}
