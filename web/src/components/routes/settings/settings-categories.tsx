import type { Accessor, Component } from "solid-js"
import { createMemo, createSignal, For, lazy, Show } from "solid-js"

import { ClipAnnouncementRow } from "@/components/routes/settings/clip-announcement-settings"
import { DangerZoneCard } from "@/components/routes/settings/danger-zone-card"
import {
  ClipDataCard,
  StorageUsageCard,
} from "@/components/routes/settings/data-card"
import { ProfileCard } from "@/components/routes/settings/profile-card"
import { SecuritySettings } from "@/components/routes/settings/security-settings"
import { SessionsCard } from "@/components/routes/settings/sessions-card"
import {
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
import {
  getClientLocale,
  LOCALE_LABELS,
  normalizeLocale,
  setClientLocale,
  SUPPORTED_LOCALES,
  t,
  type Locale,
} from "@/i18n"
import { isAdmin } from "@/lib/auth-access"
import { desktopSettings } from "@/lib/desktop/active"
import { publicConfig } from "@/lib/public-config"
import { currentUser } from "@/lib/session"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import {
  ClapperboardIcon,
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
  SlidersHorizontalIcon,
  SparklesIcon,
  UserIcon,
  UsersIcon,
  Volume2Icon,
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
  { id: "desktop", label: t("Desktop") },
  { id: "admin", label: t("Administration") },
]

// The admin panels share one chunk. A lazy component renders straight away
// once its module has loaded, so a panel preloaded while idle opens without
// the loading fallback.
const loadAdminPanels = () =>
  import("@/components/routes/settings/admin-tab-content")

const AdminAppearancePanel = lazy(loadAdminPanels, {
  export: "AdminAppearancePanel",
})
const AdminAuthPanel = lazy(loadAdminPanels, { export: "AdminAuthPanel" })
const AdminUploadLimitsPanel = lazy(loadAdminPanels, {
  export: "AdminUploadLimitsPanel",
})
const AdminTranscodingPanel = lazy(loadAdminPanels, {
  export: "AdminTranscodingPanel",
})
const AdminGameSuggestionsPanel = lazy(loadAdminPanels, {
  export: "AdminGameSuggestionsPanel",
})
const AdminUsersPanel = lazy(loadAdminPanels, { export: "AdminUsersPanel" })
const AdminGamesPanel = lazy(loadAdminPanels, { export: "AdminGamesPanel" })
const AdminWebhooksPanel = lazy(loadAdminPanels, {
  export: "AdminWebhooksPanel",
})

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
        <StorageUsageCard />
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

  function changeLocale(value: string | null) {
    const nextLocale = normalizeLocale(value)
    if (!nextLocale || nextLocale === locale()) return
    setLocale(nextLocale)
    setClientLocale(nextLocale)
    window.location.reload()
  }

  return (
    <SettingsSections>
      <SettingsSubsection id="preferences" title={t("Preferences")}>
        <SettingRows>
          <SettingRow title={t("Language")} htmlFor="locale">
            <Select value={locale()} onValueChange={changeLocale}>
              <SelectTrigger id="locale" size="sm" class="w-40">
                <SelectValue>{LOCALE_LABELS[locale()]}</SelectValue>
              </SelectTrigger>
              <SelectContent align="end">
                <For each={SUPPORTED_LOCALES}>
                  {(option) => (
                    <SelectItem value={option}>
                      {LOCALE_LABELS[option]}
                    </SelectItem>
                  )}
                </For>
              </SelectContent>
            </Select>
          </SettingRow>
          <ClipAnnouncementRow />
        </SettingRows>
      </SettingsSubsection>
    </SettingsSections>
  )
}

const loadDesktopPanels = () => import("./desktop/desktop-settings")

const CATEGORY_PANELS = {
  profile: { icon: UserIcon, Panel: ProfilePanel },
  account: { icon: ShieldUserIcon, Panel: AccountPanel },
  appearance: { icon: PaletteIcon, Panel: AppearancePanel },
  general: { icon: Settings2Icon, Panel: GeneralPanel },
  storage: { icon: DatabaseIcon, Panel: StoragePanel },
  desktop: {
    icon: ClapperboardIcon,
    Panel: lazy(loadDesktopPanels, { export: "DesktopCapturePanel" }),
  },
  "desktop/quality": {
    icon: SlidersHorizontalIcon,
    Panel: lazy(loadDesktopPanels, { export: "DesktopQualityPanel" }),
  },
  "desktop/audio": {
    icon: Volume2Icon,
    Panel: lazy(loadDesktopPanels, { export: "DesktopAudioPanel" }),
  },
  "desktop/app": {
    icon: MonitorIcon,
    Panel: lazy(loadDesktopPanels, { export: "DesktopAppPanel" }),
  },
  "admin/branding": { icon: PaintbrushIcon, Panel: AdminAppearancePanel },
  "admin/authentication": { icon: KeyRoundIcon, Panel: AdminAuthPanel },
  "admin/upload-limits": {
    icon: GaugeIcon,
    Panel: AdminUploadLimitsPanel,
  },
  "admin/transcoding": { icon: FilmIcon, Panel: AdminTranscodingPanel },
  "admin/game-suggestions": {
    icon: SparklesIcon,
    Panel: AdminGameSuggestionsPanel,
  },
  "admin/users": { icon: UsersIcon, Panel: AdminUsersPanel },
  "admin/games": { icon: Gamepad2Icon, Panel: AdminGamesPanel },
  "admin/webhooks": { icon: WebhookIcon, Panel: AdminWebhooksPanel },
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
    const host = desktopSettings()
    const hasAppSettings =
      typeof host?.openConnect === "function" ||
      typeof host?.openLogsFolder === "function" ||
      (typeof host?.autostart?.getState === "function" &&
        typeof host.autostart.setEnabled === "function")
    return ALL_CATEGORIES.filter(
      (category) =>
        (category.group !== "admin" || admin) &&
        (category.group !== "desktop" || host !== null) &&
        (category.id !== "desktop/app" || hasAppSettings),
    )
  })
}
