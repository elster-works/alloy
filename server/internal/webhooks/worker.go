package webhooks

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/work"
)

// pendingDelivery is the next queued delivery with its webhook.
type pendingDelivery struct {
	id        string
	createdAt time.Time
	attempts  int
	due       time.Time
	clipID    *string
	event     string
	webhookID string
	target    Target
	// previousMessageID is the message this webhook last posted for the
	// same clip, for message providers; an admin re-announce edits it.
	previousMessageID string
}

// nextPendingSQL picks the delivery due first. A webhook accepts nothing before
// its deliver_after, however long its own deliveries have been due, and its
// oldest due delivery goes first. A paused webhook holds its queue; the admin
// update wakes the worker when it is enabled again. $1 lists the deliveries
// whose last outcome is still unrecorded.
//
// Message ids belong to a clip AND a configured webhook: each destination
// can be edited or retried independently of the others. The subquery runs
// for the one selected row only.
const nextPendingSQL = `
select d.id, d.created_at, d.attempts, greatest(d.next_attempt_at, w.deliver_after) as due,
	d.clip_id, d.event, w.id, w.provider, w.url, coalesce(w.secret, ''),
	coalesce((
		select p.discord_message_id from webhook_delivery p
		where w.provider in ('discord', 'fluxer')
			and p.webhook_id = w.id and p.clip_id = d.clip_id
			and p.status = 'succeeded' and p.discord_message_id is not null
		order by p.delivered_at desc nulls last, p.id desc
		limit 1
	), '')
from webhook w
	cross join lateral (
		select n.id, n.created_at, n.attempts, n.next_attempt_at, n.clip_id, n.event
		from webhook_delivery n
		where n.webhook_id = w.id and n.status = 'pending' and n.id <> all($1::uuid[])
		order by n.next_attempt_at, n.created_at
		limit 1
	) d
where w.enabled
order by due, d.next_attempt_at, d.created_at
limit 1`

// outcome is how one delivery step ended, to be recorded on its row.
type outcome struct {
	row pendingDelivery
	// skipped says why nothing was sent and nothing will be; "" for an
	// attempt, whose result counts.
	skipped string
	result  Result
	at      time.Time
	// recordAt is when to try recording it again after a failure.
	recordAt time.Time
}

// deliverNextPending is one step of the worker.
func (s *Service) deliverNextPending(ctx context.Context) (work.RunResult, error) {
	recordAt := s.recordOverdue(ctx)
	unrecorded := make([]string, len(s.unrecorded))
	for i, o := range s.unrecorded {
		unrecorded[i] = o.row.id
	}
	var row pendingDelivery
	err := s.pool.QueryRow(ctx, nextPendingSQL, unrecorded).Scan(
		&row.id, &row.createdAt, &row.attempts, &row.due, &row.clipID, &row.event,
		&row.webhookID, &row.target.Provider, &row.target.URL, &row.target.Secret, &row.previousMessageID,
	)
	if db.IsNoRows(err) {
		return work.RunResult{NextRunAt: recordAt}, nil
	}
	if err != nil {
		return work.RunResult{}, fmt.Errorf("select pending webhook delivery: %w", err)
	}
	if row.due.After(s.now()) {
		if recordAt.IsZero() || row.due.Before(recordAt) {
			recordAt = row.due
		}
		return work.RunResult{NextRunAt: recordAt}, nil
	}
	s.deliver(ctx, &row)
	return work.RunResult{Worked: true}, nil
}

func (s *Service) deliver(ctx context.Context, row *pendingDelivery) {
	if row.clipID == nil {
		s.finish(ctx, &outcome{row: *row, skipped: "Delivery has no clip"})
		return
	}

	payload, err := ClipPublished(ctx, s.pool, s.origin, *row.clipID, row.id, row.createdAt)
	// Shutdown stops between deliveries, never during one: once the request
	// is out, its result must be recorded or a restart resends the message.
	if ctx.Err() != nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err != nil {
		s.finish(ctx, &outcome{row: *row, result: Result{Error: "Could not build webhook payload: " + err.Error()}})
		return
	}
	if payload == nil {
		s.finish(ctx, &outcome{row: *row, skipped: "Clip is no longer announceable"})
		return
	}

	msg := Message{
		DeliveryID: row.id,
		Event:      row.event,
		Content:    MessageContent(payload),
		Body:       payload,
		MessageID:  row.previousMessageID,
	}
	result := s.sender.Send(ctx, row.target, msg)
	s.finish(ctx, &outcome{row: *row, result: result})
	if result.OK && isMessageProvider(row.target.Provider) && result.MessageID == "" {
		s.log.Warn("webhook delivery returned no message id", "delivery", row.id)
	}
}

// finish records an outcome. When that fails the delivery is still pending and
// due, so it is set aside: selected again it would send its message twice and
// keep every other destination waiting. The next steps retry the recording
// alone.
func (s *Service) finish(ctx context.Context, o *outcome) {
	o.at = s.now()
	if err := s.record(ctx, o); err != nil {
		o.recordAt = o.at.Add(retryBackoff)
		s.unrecorded = append(s.unrecorded, o)
		s.log.Error("could not record webhook delivery; it is set aside", "delivery", o.row.id, "err", err)
	}
}

// recordOverdue records the outcomes set aside that are due for another try. It
// returns when the next one is, or zero.
func (s *Service) recordOverdue(ctx context.Context) (next time.Time) {
	now := s.now()
	s.unrecorded = slices.DeleteFunc(s.unrecorded, func(o *outcome) bool {
		if !o.recordAt.After(now) {
			err := s.record(ctx, o)
			if err == nil {
				return true
			}
			o.recordAt = now.Add(retryBackoff)
			s.log.Error("could not record webhook delivery; it stays set aside", "delivery", o.row.id, "err", err)
		}
		if next.IsZero() || o.recordAt.Before(next) {
			next = o.recordAt
		}
		return false
	})
	return next
}

// record stores an outcome on its delivery and, for an attempt, on its webhook.
// Shutdown does not interrupt it.
func (s *Service) record(ctx context.Context, o *outcome) error {
	ctx = context.WithoutCancel(ctx)
	if o.skipped != "" {
		return s.recordSkip(ctx, o.row.id, o.skipped)
	}
	return s.recordAttempt(ctx, o)
}

// recordAttempt stores the outcome of one attempt on the delivery and on its
// webhook, and decides the retry.
func (s *Service) recordAttempt(ctx context.Context, o *outcome) error {
	row, result, attemptedAt := &o.row, &o.result, o.at
	attempts := row.attempts + 1
	status := "succeeded"
	var nextAttempt *time.Time
	var deliveryError, messageID *string
	var deliveredAt *time.Time
	var holdUntil time.Time
	if result.OK {
		deliveredAt = &attemptedAt
		messageID = db.NullIfEmpty(result.MessageID)
	} else {
		// Every error passes through here, whatever words it quotes.
		deliveryError = new(db.CleanText(result.Error, lastErrorMaxChars))
		status = "pending"
		if attempts >= MaxAttempts {
			status = "failed"
		}
		backoff := time.Duration(attempts) * retryBackoff
		if hold := result.hold(backoff); hold > 0 {
			// The webhook holds its whole queue, even when this was the final
			// attempt. This delivery stays due and keeps its place in it.
			holdUntil = attemptedAt.Add(hold)
		} else {
			nextAttempt = new(attemptedAt.Add(backoff))
		}
	}

	updated := false
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			update webhook_delivery set attempts = attempts + 1, response_status = $2,
				discord_message_id = $3, status = $4, error = $5,
				next_attempt_at = coalesce($6, next_attempt_at), delivered_at = $7
			where id = $1 and status = 'pending' and attempts = $8`,
			row.id, result.StatusPtr(), messageID, status, deliveryError, nextAttempt, deliveredAt, row.attempts)
		if err != nil {
			return fmt.Errorf("record webhook delivery attempt: %w", err)
		}
		// Gone (its webhook was deleted meanwhile, cascading) or recorded
		// before by a commit whose answer got lost: nothing to record.
		if tag.RowsAffected() == 0 {
			return nil
		}
		updated = true

		if !holdUntil.IsZero() {
			if err := holdDeliveries(ctx, tx, row.webhookID, row.target.URL, holdUntil); err != nil {
				return err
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
		s.log.Error("webhook delivery gave up", "delivery", row.id, "attempts", attempts, "err", *deliveryError)
	} else {
		if nextAttempt == nil {
			nextAttempt = &holdUntil
		}
		s.log.Warn("webhook delivery failed; retrying", "delivery", row.id,
			"retryAt", nextAttempt.UTC().Format(time.RFC3339), "err", *deliveryError)
	}
	return nil
}

// recordSkip ends a delivery without sending. The row stays as the dedup
// ledger entry, so the clip is not claimed again for this webhook.
func (s *Service) recordSkip(ctx context.Context, id, reason string) error {
	if _, err := s.pool.Exec(ctx, `
		update webhook_delivery set status = 'failed', error = $2
		where id = $1 and status = 'pending'`, id, reason); err != nil {
		return fmt.Errorf("skip webhook delivery: %w", err)
	}
	return nil
}
