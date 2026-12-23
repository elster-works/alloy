import type { Component } from "solid-js"

import type { ClipPrivacy, GameRef, UserSummary } from "@/api/schema.gen"
import { t } from "@/i18n"
import { GlobeIcon, type IconProps, Link2Icon, LockIcon } from "@/ui/icons"

// The server's limits (api/openapi.yaml, UpdateClipRequest). Text counts in
// Unicode code points, which an input's `maxlength` does not.
export const CLIP_TITLE_MAX = 100
export const CLIP_DESCRIPTION_MAX = 2000
export const CLIP_MENTIONS_MAX = 50

/** Fields shared by the library editor and new uploads. Tags are bare names. */
export interface ClipMetadata {
  title: string
  description: string
  game: GameRef | null
  mentions: UserSummary[]
  tags: string[]
}

interface PrivacyOption {
  value: ClipPrivacy
  label: string
  /** Render as `<Dynamic component={option.icon} class="size-4" />`. */
  icon: Component<IconProps>
}

// Labels are read on use: this module loads before the locale's catalog does.
export const PRIVACY_BY_VALUE = {
  public: {
    value: "public",
    get label() {
      return t("Public")
    },
    icon: GlobeIcon,
  },
  unlisted: {
    value: "unlisted",
    get label() {
      return t("Unlisted")
    },
    icon: Link2Icon,
  },
  private: {
    value: "private",
    get label() {
      return t("Private")
    },
    icon: LockIcon,
  },
} satisfies Record<ClipPrivacy, PrivacyOption>
