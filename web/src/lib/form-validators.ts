import { t } from "@/i18n"
import {
  DISPLAY_NAME_MAX_LENGTH,
  USERNAME_MAX_LENGTH,
  USERNAME_MIN_LENGTH,
} from "@/lib/contracts"
import { codePointLength } from "@/lib/text-length"

const USERNAME_DISALLOWED_RE = /[\p{Cc}\p{Cs}/\\]/u
const DISPLAY_NAME_DISALLOWED_RE = /[\p{Cc}\p{Cs}]/u

/** Optional: an empty display name is valid and clears the field. */
export function validateDisplayName(value: string): string | undefined {
  const trimmed = value.trim()

  if (codePointLength(trimmed) > DISPLAY_NAME_MAX_LENGTH) {
    return t("Display name can be at most {max} characters", {
      max: DISPLAY_NAME_MAX_LENGTH,
    })
  }

  if (DISPLAY_NAME_DISALLOWED_RE.test(trimmed)) {
    return t("Display name can't contain control characters")
  }

  return undefined
}

export function validateUsername(value: string): string | undefined {
  const trimmed = value.trim()

  if (trimmed.length < USERNAME_MIN_LENGTH) {
    return t("Username can't be empty")
  }

  if (codePointLength(trimmed) > USERNAME_MAX_LENGTH) {
    return t("Username can be at most {max} characters", {
      max: USERNAME_MAX_LENGTH,
    })
  }

  if (USERNAME_DISALLOWED_RE.test(trimmed)) {
    return t("Username can't contain slashes or control characters")
  }

  return undefined
}
