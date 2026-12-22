import { query } from "@solidjs/router"

import { api } from "@/api/client"
import type { AdminWebhook, WebhookProvider } from "@/api/schema.gen"
import { t } from "@/i18n"

export type AdminWebhookRow = AdminWebhook

export const WEBHOOK_PROVIDER_LABELS = {
  discord: t("Discord"),
  fluxer: t("Fluxer"),
  generic: t("Generic"),
} satisfies Record<WebhookProvider, string>

export const WEBHOOK_URL_PLACEHOLDERS = {
  discord: "https://discord.com/api/webhooks/…",
  fluxer: "https://api.fluxer.app/webhooks/…",
  generic: "https://example.com/hooks/funkbild",
} satisfies Record<WebhookProvider, string>

/** Every webhook, newest first (the list never pages). */
export const getAdminWebhooks = query(
  async (): Promise<AdminWebhookRow[]> => (await api.listAdminWebhooks()).items,
  "adminWebhooks",
)
