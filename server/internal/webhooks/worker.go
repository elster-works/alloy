package webhooks

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/work"
)

// pendingDelivery is the next queued delivery with its webhook.
type pendingDelivery struct {
	id            string
	createdAt     time.Time
	attempts      int
	nextAttemptAt time.Time
	clipID        *string
	event         string
	webhookID     string
	target        Target
	// previousMessageID is the message this webhook last posted for the
	// same clip, for message providers; an admin re-announce edits it.
	previousMessageID string
}

// nextPendingSQL picks the delivery due first, in next-attempt then
// creation order. A paused webhook holds its queue; the admin update wakes
// the worker when it is enabled again.
//
// Message ids belong to a clip AND a configured webhook: each destination
// can be edited or retried independently of the others. The subquery runs
// for the one selected row only.
const nextPendingSQL = `
select d.id, d.created_at, d.attempts, d.next_attempt_at, d.clip_id, d.event,
	w.id, w.provider, w.url, coalesce(w.secret, ''),
	coalesce((
		select p.discord_message_id from webhook_delivery p
		where w.provider in ('discord', 'fluxer')
			and p.webhook_id = d.webhook_id and p.clip_id = d.clip_id
			and p.status = 'succeeded' and p.discord_message_id is not null
		order by p.delivered_at desc nulls last, p.id desc
		limit 1
	), '')
from webhook_delivery d
	join webhook w on w.id = d.webhook_id
where d.status = 'pending' and w.enabled
order by d.next_attempt_at, d.created_at
limit 1`

// deliverNextPending is one step of the worker.
func (s *Service) deliverNextPending(ctx context.Context) (work.RunResult, error) {
	var row pendingDelivery
	err := s.pool.QueryRow(ctx, nextPendingSQL).Scan(
		&row.id, &row.createdAt, &row.attempts, &row.nextAttemptAt, &row.clipID, &row.event,
		&row.webhookID, &row.target.Provider, &row.target.URL, &row.target.Secret, &row.previousMessageID,
	)
	if db.IsNoRows(err) {
		return work.RunResult{}, nil
	}
	if err != nil {
		return work.RunResult{}, fmt.Errorf("select pending webhook delivery: %w", err)
	}
	if row.nextAttemptAt.After(s.now()) {
		return work.RunResult{NextRunAt: row.nextAttemptAt}, nil
	}
	if err := s.deliver(ctx, &row); err != nil {
		return work.RunResult{}, err
	}
	return work.RunResult{Worked: true}, nil
}

func (s *Service) deliver(ctx context.Context, row *pendingDelivery) error {
	if row.clipID == nil {
		return s.skipDelivery(ctx, row.id, "Delivery has no clip")
	}

	payload, err := ClipPublished(ctx, s.pool, s.origin, *row.clipID, row.id, row.createdAt)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return s.recordAttempt(ctx, row, Result{Error: "Could not build webhook payload: " + err.Error()})
	}
	if payload == nil {
		return s.skipDelivery(ctx, row.id, "Clip is no longer announceable")
	}
	// Shutdown stops between deliveries, never during one: once the request
	// is out, its result must be recorded or a restart resends the message.
	if ctx.Err() != nil {
		return nil
	}
	ctx = context.WithoutCancel(ctx)

	msg := Message{
		DeliveryID: row.id,
		Event:      row.event,
		Content:    MessageContent(payload),
		Body:       payload,
		MessageID:  row.previousMessageID,
	}
	result := s.sender.Send(ctx, row.target, msg)
	if err := s.recordAttempt(ctx, row, result); err != nil {
		return err
	}
	if result.OK && isMessageProvider(row.target.Provider) && result.MessageID == "" {
		s.log.Warn("webhook delivery returned no message id", "delivery", row.id)
	}
	return nil
}

// recordAttempt stores the outcome of one attempt on the delivery and on its
// webhook, and decides the retry.
func (s *Service) recordAttempt(ctx context.Context, row *pendingDelivery, result Result) error {
	attemptedAt := s.now()
	attempts := row.attempts + 1
	status := "succeeded"
	nextAttempt := attemptedAt
	var deliveryError, messageID *string
	var deliveredAt *time.Time
	var holdUntil time.Time
	if result.OK {
		deliveredAt = &attemptedAt
		messageID = db.NullIfEmpty(result.MessageID)
	} else {
		deliveryError = &result.Error
		// Respect the endpoint's pause even on this delivery's final attempt.
		delay := time.Duration(attempts) * retryBackoff
		if result.HasRetryAfter {
			delay = min(maxRetryAfter, max(minRetryAfter, result.RetryAfter))
			holdUntil = attemptedAt.Add(delay)
		}
		if attempts >= MaxAttempts {
			status = "failed"
		} else {
			status = "pending"
			nextAttempt = attemptedAt.Add(delay)
		}
	}

	updated := false
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			update webhook_delivery set attempts = attempts + 1, response_status = $2,
				discord_message_id = $3, status = $4, error = $5, next_attempt_at = $6,
				delivered_at = $7
			where id = $1 and status = 'pending'`,
			row.id, result.StatusPtr(), messageID, status, deliveryError, nextAttempt, deliveredAt)
		if err != nil {
			return fmt.Errorf("record webhook delivery attempt: %w", err)
		}
		// Gone (its webhook was deleted meanwhile, cascading) or no longer
		// pending: nothing to record.
		if tag.RowsAffected() == 0 {
			return nil
		}
		updated = true

		// Other queued deliveries for this endpoint must wait too.
		if !holdUntil.IsZero() {
			if _, err := tx.Exec(ctx, `
				update webhook_delivery set next_attempt_at = greatest(next_attempt_at, $2)
				where webhook_id = $1 and status = 'pending'`, row.webhookID, holdUntil); err != nil {
				return fmt.Errorf("hold webhook queue: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `
			update webhook set last_delivery_at = $2, last_delivery_status = $3,
				last_delivery_error = $4,
				consecutive_failures = case when $5 then 0 else consecutive_failures + 1 end,
				updated_at = $2
			where id = $1`,
			row.webhookID, attemptedAt, result.StatusPtr(), deliveryError, result.OK); err != nil {
			return fmt.Errorf("record webhook delivery status: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if !updated || result.OK {
		return nil
	}
	if status == "failed" {
		s.log.Error("webhook delivery gave up", "delivery", row.id, "attempts", attempts, "err", result.Error)
	} else {
		s.log.Warn("webhook delivery failed; retrying", "delivery", row.id,
			"retryAt", nextAttempt.UTC().Format(time.RFC3339), "err", result.Error)
	}
	return nil
}

// skipDelivery ends a delivery without sending. The row stays as the dedup
// ledger entry, so the clip is not claimed again for this webhook.
func (s *Service) skipDelivery(ctx context.Context, id, reason string) error {
	if _, err := s.pool.Exec(ctx, `
		update webhook_delivery set status = 'failed', error = $2
		where id = $1 and status = 'pending'`, id, reason); err != nil {
		return fmt.Errorf("skip webhook delivery: %w", err)
	}
	return nil
}
