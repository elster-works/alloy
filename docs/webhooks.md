# Webhooks

Configure webhooks under **Settings → Administration → Webhooks**.

Funkbild announces each public clip once per webhook when it finishes encoding
or is made public. Admins can reannounce a clip from its menu, and authors can
opt out under **Settings → Account**.

Deliveries retry up to five times and wait while a webhook is paused. If an
endpoint responds with a rate limit or `Retry-After`, Funkbild holds deliveries
for that webhook alone until the window ends or the webhook URL changes.

## Payload formats

Discord and Fluxer webhooks receive the clip URL as message content so the
client renders an embedded preview.

Generic webhooks receive a JSON `POST` matching `WebhookClipPublishedPayload` in
[`api/openapi.yaml`](../api/openapi.yaml) with these headers:

- `X-Funkbild-Event`: `clip.published`, or `test` when triggered from the admin
  test button.
- `X-Funkbild-Delivery`: a UUID that stays stable across retries so receivers
  can deduplicate deliveries.
- `X-Funkbild-Signature`: `sha256=<hex>` HMAC-SHA256 of the raw request body
  when a signing secret is set. Verify it against the exact bytes before parsing
  JSON.
