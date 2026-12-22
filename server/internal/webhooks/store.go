package webhooks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// ErrNotFound is returned for an unknown webhook id.
var ErrNotFound = errors.New("webhook not found")

// InvalidURLError rejects an endpoint URL that breaks its provider's rules.
// Message is meant for the admin.
type InvalidURLError struct{ Message string }

func (e *InvalidURLError) Error() string { return e.Message }

// Webhook is a configured webhook as admins see it. The secret never leaves
// this package: only whether one is set.
type Webhook struct {
	ID       string
	Name     string
	Provider string
	// URL is stored verbatim; MaskedURL is what may be shown.
	URL                 string
	SecretSet           bool
	Enabled             bool
	LastDeliveryAt      *time.Time
	LastDeliveryStatus  *int32
	LastDeliveryError   *string
	ConsecutiveFailures int32
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// MaskedURL is the URL with a message provider's token hidden.
func (w *Webhook) MaskedURL() string { return MaskURL(w.Provider, w.URL) }

const webhookColumns = `id, name, provider, url, coalesce(secret, '') <> '', enabled, last_delivery_at,
	last_delivery_status, last_delivery_error, consecutive_failures, created_at, updated_at`

func scanWebhook(row pgx.Row) (Webhook, error) {
	var w Webhook
	err := row.Scan(&w.ID, &w.Name, &w.Provider, &w.URL, &w.SecretSet, &w.Enabled, &w.LastDeliveryAt,
		&w.LastDeliveryStatus, &w.LastDeliveryError, &w.ConsecutiveFailures, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// List returns every webhook, newest first.
func (s *Service) List(ctx context.Context) ([]Webhook, error) {
	out, err := db.Collect(ctx, s.pool, func(r pgx.CollectableRow) (Webhook, error) { return scanWebhook(r) },
		`select `+webhookColumns+` from webhook order by created_at desc, id desc`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	return out, nil
}

func loadError(id string, err error) error {
	if db.IsNoRows(err) {
		return ErrNotFound
	}
	return fmt.Errorf("load webhook %s: %w", id, err)
}

// CreateInput is a new webhook. Strings are already trimmed and
// length-checked by the caller.
type CreateInput struct {
	Name     string
	Provider string
	URL      string
	// Secret "" means none.
	Secret  string
	Enabled bool
}

// Create adds a webhook. A URL that breaks the provider's rules is an
// *InvalidURLError.
func (s *Service) Create(ctx context.Context, in CreateInput) (Webhook, error) {
	if problem := URLProblem(in.Provider, in.URL); problem != "" {
		return Webhook{}, &InvalidURLError{problem}
	}
	w, err := scanWebhook(s.pool.QueryRow(ctx, `
		insert into webhook (name, provider, url, secret, enabled)
		values ($1, $2, $3, $4, $5)
		returning `+webhookColumns,
		in.Name, in.Provider, in.URL, db.NullIfEmpty(in.Secret), in.Enabled))
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	return w, nil
}

// UpdateInput is a partial update; nil fields are left alone. A Secret of
// "" removes the stored secret.
type UpdateInput struct {
	Name    *string
	URL     *string
	Secret  *string
	Enabled *bool
}

// Update edits a webhook: ErrNotFound for an unknown id, *InvalidURLError
// for a URL that breaks the existing provider's rules. Re-enabling a paused
// webhook wakes the worker so the held queue goes out now rather than at the
// next reconciliation scan.
func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (Webhook, error) {
	var resumed bool
	w, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (Webhook, error) {
		var provider string
		var enabled bool
		if err := tx.QueryRow(ctx, `select provider, enabled from webhook where id = $1 for update`, id).
			Scan(&provider, &enabled); err != nil {
			return Webhook{}, loadError(id, err)
		}
		if in.URL != nil {
			if problem := URLProblem(provider, *in.URL); problem != "" {
				return Webhook{}, &InvalidURLError{problem}
			}
		}
		resumed = in.Enabled != nil && *in.Enabled && !enabled
		updated, err := scanWebhook(tx.QueryRow(ctx, `
			update webhook set
				name = coalesce($2, name),
				url = coalesce($3, url),
				secret = case when $4::text is null then secret else nullif($4, '') end,
				enabled = coalesce($5, enabled),
				updated_at = $6
			where id = $1
			returning `+webhookColumns,
			id, in.Name, in.URL, in.Secret, in.Enabled, s.now()))
		if err != nil {
			return Webhook{}, fmt.Errorf("update webhook %s: %w", id, err)
		}
		return updated, nil
	})
	if err != nil {
		return Webhook{}, err
	}
	if resumed {
		s.worker.Wake()
	}
	return w, nil
}

// Delete removes a webhook with its delivery history and queue (by cascade),
// or returns ErrNotFound.
func (s *Service) Delete(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `delete from webhook where id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete webhook %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Test sends one test message to a webhook, enabled or not, and returns the
// outcome, or ErrNotFound.
//
// It deliberately does not touch webhook_delivery or the webhook's delivery
// status: a test is not an announcement, and recording one would consume
// nothing and prove nothing about which clips have been sent.
func (s *Service) Test(ctx context.Context, id string) (Result, error) {
	var target Target
	if err := s.pool.QueryRow(ctx, `select provider, url, coalesce(secret, '') from webhook where id = $1`, id).
		Scan(&target.Provider, &target.URL, &target.Secret); err != nil {
		return Result{}, loadError(id, err)
	}
	deliveryID := httpx.NewUUID()
	return s.sender.Send(ctx, target, Message{
		DeliveryID: deliveryID,
		Event:      EventTest,
		Content:    TestMessageContent,
		Body: TestPayload{
			Event:      EventTest,
			DeliveryID: deliveryID,
			Timestamp:  httpx.Time(s.now()),
		},
	}), nil
}
