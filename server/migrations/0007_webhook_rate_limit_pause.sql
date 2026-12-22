-- When the endpoint's last rate limit ends. NULL or a past time means the
-- webhook accepts deliveries.
ALTER TABLE webhook ADD COLUMN deliver_after timestamptz;

-- The delivery worker reads the next pending delivery of each webhook.
CREATE INDEX webhook_delivery_next_idx ON webhook_delivery (webhook_id, next_attempt_at, created_at) WHERE status = 'pending';
DROP INDEX webhook_delivery_pending_idx;
