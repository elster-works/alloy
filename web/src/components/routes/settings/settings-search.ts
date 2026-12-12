import { getRuntimeLocale, message, translate, type Locale } from "@/i18n"

export type SettingsGroup = "account" | "desktop" | "admin"

interface SettingsKeyword {
  label: string
  english: string
}

export interface SettingsSearchCategory {
  id: SettingsCategoryId
  group: SettingsGroup
  label: string
  title?: string
  description: string
  /** Original category copy keeps English category searches working. */
  englishLabel: string
  englishDescription: string
  /** Match either spelling, but show the localized option name in the hint. */
  keywords: SettingsKeyword[]
}

interface CategorySpec {
  id: string
  group: SettingsGroup
  label: string
  title?: string
  description: string
  options: readonly string[]
  aliases: readonly SettingsKeyword[]
}

/** Associate English synonyms with a translated control; leave technical names intact. */
function alias(english: string, label = english): SettingsKeyword {
  return { english, label }
}

// The same category metadata feeds the sidebar and search. Keep options as
// existing UI phrases so the displayed match hint uses the selected language.
// An id is also the page's address under /settings/.
const CATEGORIES = [
  {
    id: "profile",
    group: "account",
    label: message("Profile"),
    description: message("Your avatar, banner, display name, and username."),
    options: [
      message("Identity"),
      message("Username"),
      message("Display name"),
      message("Avatar"),
      message("Banner"),
    ],
    aliases: [alias("profile picture", message("Avatar"))],
  },
  {
    id: "account",
    group: "account",
    label: message("Account"),
    description: message(
      "Sign-in methods, sessions, and disabling or deleting your account.",
    ),
    options: [
      message("Passkeys"),
      message("Recovery key"),
      message("Linked accounts"),
      message("Sign-in methods"),
      message("Sessions"),
      message("Sign out other sessions"),
      message("Danger zone"),
      message("Disable account"),
      message("Delete account"),
    ],
    aliases: [
      alias("security", message("Sign-in methods")),
      alias("connected accounts", message("Linked accounts")),
      alias("oauth", message("Linked accounts")),
      alias("lost passkey", message("Recovery key")),
      alias("backup code", message("Recovery key")),
      alias("account recovery", message("Recovery key")),
      alias("devices", message("Sessions")),
      alias("logged in", message("Sessions")),
      alias("sign out everywhere", message("Sign out other sessions")),
      alias("deactivate", message("Disable account")),
    ],
  },
  {
    id: "appearance",
    group: "account",
    label: message("Appearance"),
    title: message("Appearance"),
    description: message("Color scheme, themes, and custom themes."),
    options: [
      message("Color scheme"),
      message("System"),
      message("Light"),
      message("Dark"),
      message("Sync across devices"),
      message("Themes"),
      message("Create theme"),
      message("Add theme"),
    ],
    aliases: [
      alias("color mode", message("Color scheme")),
      alias("dark mode", message("Color scheme")),
      alias("light mode", message("Color scheme")),
      alias("other devices", message("Sync across devices")),
      alias("palette", message("Themes")),
      alias("accent color", message("Create theme")),
      alias("custom theme", message("Create theme")),
      alias("import", message("Add theme")),
      alias("catppuccin"),
      alias("frappe"),
      alias("macchiato"),
      alias("mocha"),
      alias("latte"),
      alias("nord"),
      alias("one dark"),
      alias("one light"),
      alias("rose pine"),
      alias("moon"),
      alias("gruvbox"),
    ],
  },
  {
    id: "general",
    group: "account",
    label: message("General"),
    title: message("General"),
    description: message("Language and announcement settings."),
    options: [
      message("Language"),
      message("Preferences"),
      message("Clip announcements"),
    ],
    aliases: [
      alias("locale", message("Language")),
      alias("settings", message("Preferences")),
      alias("announcements", message("Clip announcements")),
      alias("announce clips", message("Clip announcements")),
      alias("webhooks", message("Clip announcements")),
      alias("discord", message("Clip announcements")),
    ],
  },
  {
    id: "storage",
    group: "account",
    label: message("Storage"),
    description: message("Review your storage and manage your clips."),
    options: [
      message("Storage"),
      message("Storage quota (GiB)"),
      message("Clips"),
      message("Download clips"),
      message("Delete clips"),
    ],
    aliases: [
      alias("storage usage", message("Storage")),
      alias("quota", message("Storage quota (GiB)")),
      alias("export data", message("Download clips")),
      alias("data", message("Clips")),
    ],
  },
  {
    id: "desktop",
    group: "desktop",
    label: message("Capture"),
    description: message("Recording, shortcuts and captures on this computer."),
    options: [
      message("Recording settings"),
      message("Capture source"),
      message("Game detection"),
      message("Shortcuts"),
      message("Capture folder"),
      message("Restart recorder"),
    ],
    aliases: [
      alias("desktop", message("Recording settings")),
      alias("hotkeys", message("Shortcuts")),
      alias("clips", message("Recording settings")),
    ],
  },
  {
    id: "desktop/quality",
    group: "desktop",
    label: message("Quality"),
    description: message("Video quality, encoding and replay length."),
    options: [
      message("Quality preset"),
      message("Resolution"),
      message("Frame rate"),
      message("Bitrate"),
      message("Video encoder"),
      message("Codec"),
      message("Replay length"),
      message("Buffer storage"),
    ],
    aliases: [
      alias("desktop", message("Quality preset")),
      alias("fps", message("Frame rate")),
      alias("gpu", message("Video encoder")),
    ],
  },
  {
    id: "desktop/audio",
    group: "desktop",
    label: message("Audio"),
    description: message("Recording sources, volume and notification sounds."),
    options: [
      message("Devices"),
      message("Applications"),
      message("Notification sounds"),
      message("Sound file"),
    ],
    aliases: [
      alias("desktop", message("Audio sources")),
      alias("microphone", message("Devices")),
    ],
  },
  {
    id: "desktop/app",
    group: "desktop",
    label: message("App"),
    description: message("Server connection, startup and desktop logs."),
    options: [
      message("Switch server"),
      message("Start Alloy when I sign in"),
      message("Open logs"),
    ],
    aliases: [
      alias("desktop", message("Connected server")),
      alias("autostart", message("Start Alloy when I sign in")),
    ],
  },
  {
    id: "admin/branding",
    group: "admin",
    label: message("Branding"),
    title: message("Branding"),
    description: message("The server's accent color and login backdrop."),
    options: [
      message("Accent color"),
      message("Light mode accent"),
      message("Dark mode accent"),
      message("Login"),
      message("Login backdrop"),
      message("Show the backdrop"),
      message("Blur"),
    ],
    aliases: [
      alias("appearance", message("Branding")),
      alias("theme color", message("Accent color")),
      alias("server accent", message("Accent color")),
      alias("login page", message("Login backdrop")),
      alias("splash", message("Login backdrop")),
      alias("darkening", message("Login backdrop")),
      alias("custom backdrop", message("Login backdrop")),
      alias("regenerate", message("Login backdrop")),
      alias("branding", message("Login backdrop")),
    ],
  },
  {
    id: "admin/authentication",
    group: "admin",
    label: message("Authentication"),
    title: message("Authentication"),
    description: message(
      "Registration, passkeys, browsing access, and single sign-on.",
    ),
    options: [
      message("Passkeys"),
      message("Registration"),
      message("Open registrations"),
      message("Require sign-in to browse"),
      message("Single sign-on"),
    ],
    aliases: [
      alias("auth", message("Authentication")),
      alias("oauth", message("Single sign-on")),
      alias("oidc", message("Single sign-on")),
      alias("sso", message("Single sign-on")),
      alias("registrations", message("Registration")),
      alias("passkey", message("Passkeys")),
      alias("provider", message("Single sign-on")),
    ],
  },
  {
    id: "admin/upload-limits",
    group: "admin",
    label: message("Upload limits"),
    description: message(
      "Screenshot size and resolution, profile images, game artwork, storage quotas, and upload links.",
    ),
    options: [
      message("Screenshots"),
      message("Screenshot size (MiB)"),
      message("Screenshot resolution (megapixels)"),
      message("Avatar size (MiB)"),
      message("Profile banner size (MiB)"),
      message("Game artwork size (MiB)"),
      message("Default storage quota (GiB)"),
      message("Upload link lifetime (minutes)"),
    ],
    aliases: [
      alias("image limits"),
      alias("file size"),
      alias("megapixels"),
      alias("quota", message("Default storage quota (GiB)")),
    ],
  },
  {
    id: "admin/transcoding",
    group: "admin",
    label: message("Transcoding"),
    title: message("Transcoding"),
    description: message(
      "Video codec, hardware acceleration, quality, audio, and the rendition ladder for new uploads.",
    ),
    options: [
      message("Quality"),
      message("Audio"),
      message("Audio bitrate"),
      message("Video codec"),
      message("Hardware acceleration"),
      message("Rendition ladder"),
    ],
    aliases: [
      alias("renditions", message("Rendition ladder")),
      alias("h264"),
      alias("hevc"),
      alias("av1"),
      alias("nvenc"),
      alias("quick sync"),
      alias("qsv"),
      alias("vaapi"),
      alias("videotoolbox"),
      alias("ffmpeg"),
      alias("jellyfin"),
      alias("1080p", message("Rendition ladder")),
      alias("720p", message("Rendition ladder")),
      alias("480p", message("Rendition ladder")),
      alias("re-encode", message("Transcoding")),
    ],
  },
  {
    id: "admin/game-suggestions",
    group: "admin",
    label: message("Game suggestions"),
    title: message("Game suggestions"),
    description: message(
      "The classifier that suggests the game of a new upload, and its model.",
    ),
    options: [
      message("Classifier"),
      message("Classifier URL"),
      message("Model"),
    ],
    aliases: [
      alias("alloy-ml"),
      alias("status", message("Classifier")),
      alias("machine learning", message("Classifier")),
      alias("game detection", message("Game suggestions")),
      alias("identify games", message("Game suggestions")),
      alias("hugging face", message("Model")),
      alias("huggingface", message("Model")),
      alias("repository", message("Model")),
    ],
  },
  {
    id: "admin/users",
    group: "admin",
    label: message("Users"),
    description: message("Edit user accounts, roles, and moderation state."),
    options: [
      message("Users"),
      message("Role"),
      message("Ban"),
      message("Storage quota (GiB)"),
    ],
    aliases: [
      alias("user accounts", message("Users")),
      alias("roles", message("Role")),
      alias("moderation", message("Ban")),
    ],
  },
  {
    id: "admin/games",
    group: "admin",
    label: message("Games"),
    description: message("Create custom games and manage their artwork."),
    options: [
      message("Games"),
      message("Artwork"),
      message("Cover"),
      message("Logo"),
      message("Icon"),
    ],
    aliases: [
      alias("custom games", message("Games")),
      alias("hero", message("Artwork")),
    ],
  },
  {
    id: "admin/webhooks",
    group: "admin",
    label: message("Webhooks"),
    description: message(
      "Announce published clips to Discord or your own endpoint.",
    ),
    options: [message("Clip announcements"), message("Signing secret")],
    aliases: [
      alias("discord"),
      alias("announcements", message("Clip announcements")),
      alias("announce clips", message("Clip announcements")),
      alias("integrations", message("Webhooks")),
      alias("hmac", message("Signing secret")),
    ],
  },
] as const satisfies readonly CategorySpec[]

export type SettingsCategoryId = (typeof CATEGORIES)[number]["id"]

export function settingsSearchCategories(
  locale: Locale = getRuntimeLocale(),
): SettingsSearchCategory[] {
  return CATEGORIES.map((spec) => {
    const category: SettingsSearchCategory = {
      id: spec.id,
      group: spec.group,
      label: translate(locale, spec.label),
      description: translate(locale, spec.description),
      englishLabel: `${spec.label} ${"title" in spec ? spec.title : ""}`,
      englishDescription: spec.description,
      keywords: [
        ...spec.options.map((option) => ({
          label: translate(locale, option),
          english: option,
        })),
        ...spec.aliases.map((alias) => ({
          label: translate(locale, alias.label),
          english: alias.english,
        })),
      ],
    }
    if ("title" in spec) category.title = translate(locale, spec.title)
    return category
  })
}

function normalizeSearch(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/ä/g, "ae")
    .replace(/ö/g, "oe")
    .replace(/ü/g, "ue")
    .replace(/ß/g, "ss")
    .replace(/\s+/g, " ")
}

export function searchSettingsCategories<T extends SettingsSearchCategory>(
  categories: readonly T[],
  query: string,
): { category: T; hint: string | null }[] {
  const normalized = normalizeSearch(query)
  if (!normalized)
    return categories.map((category) => ({ category, hint: null }))

  return categories.flatMap((category) => {
    const inLabel = normalizeSearch(
      `${category.label} ${category.title ?? ""} ${category.englishLabel}`,
    ).includes(normalized)
    const inDescription = normalizeSearch(
      `${category.description} ${category.englishDescription}`,
    ).includes(normalized)
    const matchedKeyword =
      category.keywords.find(
        (keyword) =>
          normalizeSearch(keyword.label).includes(normalized) ||
          normalizeSearch(keyword.english).includes(normalized),
      )?.label ?? null
    if (!inLabel && !inDescription && !matchedKeyword) return []
    return [{ category, hint: inLabel ? null : matchedKeyword }]
  })
}
