import { getRuntimeLocale, message, translate, type Locale } from "@/i18n"

export type SettingsGroup = "account" | "admin"

// Plain entries are searchable in English and in the active locale. A tuple
// gives the translated hint for a group of additional English search terms.
type Keyword = string | readonly [label: string, ...aliases: string[]]

interface CategorySpec {
  id: string
  label: string
  title?: string
  description: string
  keywords: readonly Keyword[]
}

// The same category metadata feeds the sidebar and search. Keep options as
// existing UI phrases so the displayed match hint uses the selected language.
// An id is also the page's address under /settings/.
const CATEGORIES = [
  {
    id: "profile",
    label: message("Profile"),
    description: message("Choose how you appear on your profile and clips."),
    keywords: [
      message("Identity"),
      message("Username"),
      message("Display name"),
      message("Avatar"),
      message("Banner"),
      [message("Avatar"), "profile picture"],
    ],
  },
  {
    id: "account",
    label: message("Account"),
    description: message(
      "Manage your preferences, sign-in methods, and sessions.",
    ),
    keywords: [
      message("Language"),
      message("Preferences"),
      message("Clip announcements"),
      [message("Language"), "locale"],
      [message("Preferences"), "settings"],
      [
        message("Clip announcements"),
        "announcements",
        "announce clips",
        "webhooks",
        "discord",
      ],
      [message("General"), "general"],
      message("Passkeys"),
      message("Recovery key"),
      message("Linked accounts"),
      message("Sign-in methods"),
      message("Sessions"),
      message("Sign out other sessions"),
      message("Danger zone"),
      message("Disable account"),
      message("Delete account"),
      [message("Sign-in methods"), "security"],
      [message("Linked accounts"), "connected accounts", "oauth"],
      [
        message("Recovery key"),
        "lost passkey",
        "backup code",
        "account recovery",
      ],
      [message("Sessions"), "devices", "logged in"],
      [message("API tokens"), "personal access tokens", "pat", "bearer"],
      [message("Sign out other sessions"), "sign out everywhere"],
      [message("Disable account"), "deactivate"],
    ],
  },
  {
    id: "appearance",
    label: message("Appearance"),
    title: message("Appearance"),
    description: message("Choose a color scheme or create your own theme."),
    keywords: [
      message("Color scheme"),
      message("System"),
      message("Light"),
      message("Dark"),
      message("Sync across devices"),
      message("Themes"),
      message("Create theme"),
      message("Add theme"),
      [message("Color scheme"), "color mode", "dark mode", "light mode"],
      [message("Sync across devices"), "other devices"],
      [message("Themes"), "palette"],
      [message("Create theme"), "custom theme"],
      [message("Accent color"), "accent color", "theme color"],
      [message("Add theme"), "import"],
      "catppuccin",
      "frappe",
      "macchiato",
      "mocha",
      "latte",
      "nord",
      "one dark",
      "one light",
      "rose pine",
      "moon",
      "gruvbox",
    ],
  },
  {
    id: "storage",
    label: message("Storage"),
    description: message("Review your storage and manage your clips."),
    keywords: [
      message("Storage"),
      message("Storage quota (GiB)"),
      message("Clips"),
      message("Download clips"),
      message("Delete clips"),
      [message("Storage"), "storage usage"],
      [message("Storage quota (GiB)"), "quota"],
      [message("Download clips"), "export data"],
      [message("Clips"), "data"],
    ],
  },
  {
    id: "admin/branding",
    label: message("Branding"),
    title: message("Branding"),
    description: message("Customize the sign-in page backdrop."),
    keywords: [
      message("Login"),
      message("Login backdrop"),
      message("Show public clips"),
      message("Blur"),
      message("Fade"),
      [message("Branding"), "appearance"],
      [
        message("Login backdrop"),
        "login page",
        "splash",
        "darkening",
        "custom backdrop",
        "regenerate",
        "branding",
      ],
    ],
  },
  {
    id: "admin/authentication",
    label: message("Authentication"),
    title: message("Authentication"),
    description: message(
      "Control who can register, sign in, and browse clips.",
    ),
    keywords: [
      message("Passkeys"),
      message("Registration"),
      "browsing access",
      message("Open registrations"),
      message("Require sign-in to browse"),
      message("Single sign-on"),
      [message("Authentication"), "auth"],
      [message("Single sign-on"), "oauth", "oidc", "sso"],
      [message("Registration"), "registrations"],
      [message("Passkeys"), "passkey"],
      [message("Single sign-on"), "provider"],
    ],
  },
  {
    id: "admin/upload-limits",
    label: message("Upload limits"),
    description: message(
      "Set image limits, storage quotas, and upload link lifetimes.",
    ),
    keywords: [
      message("Screenshots"),
      message("Screenshot size (MiB)"),
      message("Screenshot resolution (megapixels)"),
      message("Avatar size (MiB)"),
      message("Profile banner size (MiB)"),
      message("Game artwork size (MiB)"),
      message("Default storage quota (GiB)"),
      message("Upload link lifetime (minutes)"),
      "image limits",
      "resolution",
      "file size",
      "megapixels",
      [message("Default storage quota (GiB)"), "quota"],
    ],
  },
  {
    id: "admin/transcoding",
    label: message("Transcoding"),
    title: message("Transcoding"),
    description: message(
      "Choose how Funkbild encodes video and audio for playback.",
    ),
    keywords: [
      message("Quality"),
      message("Bitrate"),
      message("Audio"),
      message("Audio bitrate"),
      message("Video codec"),
      message("Hardware acceleration"),
      message("Rendition ladder"),
      [message("Rendition ladder"), "renditions"],
      "hdr",
      "sdr",
      "h264",
      "hevc",
      "av1",
      "nvenc",
      "quick sync",
      "qsv",
      "vaapi",
      "videotoolbox",
      "ffmpeg",
      "jellyfin",
      [message("Rendition ladder"), "1080p", "720p", "480p"],
      [message("Transcoding"), "re-encode"],
    ],
  },
  {
    id: "admin/game-suggestions",
    label: message("Game suggestions"),
    title: message("Game suggestions"),
    description: message(
      "Choose the classifier and model used to identify games in clips.",
    ),
    keywords: [
      message("Classifier"),
      message("Classifier URL"),
      message("Model"),
      "funkbild-ml",
      [message("Classifier"), "status", "machine learning"],
      [message("Game suggestions"), "game detection", "identify games"],
      [message("Model"), "hugging face", "huggingface", "repository"],
    ],
  },
  {
    id: "admin/users",
    label: message("Users"),
    description: message(
      "Manage permission groups, storage quotas, and account access.",
    ),
    keywords: [
      message("Users"),
      message("Permission groups"),
      message("Ban"),
      message("Storage quota (GiB)"),
      [message("Users"), "user accounts"],
      [message("Permission groups"), "roles", "groups"],
      [message("Ban"), "moderation"],
    ],
  },
  {
    id: "admin/groups",
    label: message("Groups"),
    title: message("Permission groups"),
    description: message(
      "Define permissions, quotas, and OIDC claim mappings.",
    ),
    keywords: [
      message("Permission groups"),
      message("Permissions"),
      message("Storage quota"),
      [
        message("Permission groups"),
        "roles",
        "access control",
        "oidc",
        "quota",
      ],
    ],
  },
  {
    id: "admin/games",
    label: message("Games"),
    description: message("Create custom games and manage their artwork."),
    keywords: [
      message("Games"),
      message("Artwork"),
      message("Cover"),
      message("Logo"),
      message("Icon"),
      [message("Games"), "custom games"],
      [message("Artwork"), "hero"],
    ],
  },
  {
    id: "admin/webhooks",
    label: message("Webhooks"),
    description: message(
      "Send new clips to Discord, Fluxer, or another service.",
    ),
    keywords: [
      message("Clip announcements"),
      message("Signing secret"),
      "discord",
      "fluxer",
      [message("Clip announcements"), "announcements", "announce clips"],
      [message("Webhooks"), "integrations"],
      [message("Signing secret"), "hmac"],
    ],
  },
] as const satisfies readonly CategorySpec[]

export type SettingsCategoryId = (typeof CATEGORIES)[number]["id"]

export type SettingsSearchCategory = ReturnType<
  typeof settingsSearchCategories
>[number]

function indexKeyword(locale: Locale, keyword: Keyword) {
  const [key, ...english] =
    typeof keyword === "string" ? ([keyword, keyword] as const) : keyword
  const label = translate(locale, key)
  return { label, terms: [label, ...english].map(normalizeSearch) }
}

export function settingsSearchCategories(locale: Locale = getRuntimeLocale()) {
  return CATEGORIES.map((spec) => {
    const group: SettingsGroup = spec.id.startsWith("admin/")
      ? "admin"
      : "account"
    const label = translate(locale, spec.label)
    const titleKey = "title" in spec ? spec.title : ""
    const title = titleKey ? translate(locale, titleKey) : undefined
    const description = translate(locale, spec.description)
    return {
      id: spec.id,
      group,
      label,
      title,
      labelSearch: normalizeSearch(
        `${label} ${title ?? ""} ${spec.label} ${titleKey}`,
      ),
      description,
      descriptionSearch: normalizeSearch(`${description} ${spec.description}`),
      keywords: spec.keywords.map((keyword) => indexKeyword(locale, keyword)),
    }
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
    if (category.labelSearch.includes(normalized))
      return [{ category, hint: null }]
    const matched = category.keywords.find((keyword) =>
      keyword.terms.some((term) => term.includes(normalized)),
    )
    if (!matched && !category.descriptionSearch.includes(normalized)) return []
    return [{ category, hint: matched?.label ?? null }]
  })
}
