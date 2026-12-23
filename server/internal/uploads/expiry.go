package uploads

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/work"
)

const (
	expiryBatchSize         = 100
	expiryReconcileInterval = 10 * time.Minute
	expiryRetry             = 5 * time.Second
)

// A ticket never outlives its pending clip: it is created with the clip, and
// finalizing, failing or deleting the clip uses or removes it in the same
// transaction. So the clip's deadline is the only one to watch.
const expiringClipsSQL = `
from clip
where status = 'pending'
  and upload_cleanup_at is not null
  and not (id = any($1::uuid[]))`

const expiryDueSQL = `select id, upload_cleanup_at ` + expiringClipsSQL + `
  and upload_cleanup_at <= now()
order by upload_cleanup_at, id
limit $2`

const expiryNextSQL = `select min(upload_cleanup_at) ` + expiringClipsSQL

// expiryWorker cleans pending uploads whose deadline passed. The clip rows
// are the durable work ledger; the in-memory cooldown only skips a clip
// whose cleanup just failed. Only the worker goroutine touches it.
type expiryWorker struct {
	s        *Service
	log      *slog.Logger
	cooldown map[string]time.Time
}

func newExpiryWorker(s *Service, log *slog.Logger) *work.SerialWorker {
	w := &expiryWorker{s: s, log: log, cooldown: map[string]time.Time{}}
	return work.NewSerialWorker(work.SerialWorkerOptions{
		ReconcileInterval: expiryReconcileInterval,
		ErrorRetry:        expiryRetry,
		RunOne:            w.runOne,
		OnError: func(err error) {
			log.Error("upload expiry coordinator failed", "err", err)
		},
	})
}

type expiryCandidate struct {
	id       string
	deadline time.Time
}

func (w *expiryWorker) runOne(ctx context.Context) (work.RunResult, error) {
	// Never nil: id = any(null) would exclude every row.
	cooling := make([]string, 0, len(w.cooldown))
	var retry time.Time
	for id, at := range w.cooldown {
		cooling = append(cooling, id)
		if retry.IsZero() || at.Before(retry) {
			retry = at
		}
	}
	candidates, err := db.Collect(ctx, w.s.deps.Pool, db.Scan(func(c *expiryCandidate) []any {
		return []any{&c.id, &c.deadline}
	}),
		expiryDueSQL, cooling, expiryBatchSize)
	if err != nil {
		return work.RunResult{}, fmt.Errorf("select expired uploads: %w", err)
	}
	if ctx.Err() != nil {
		return work.RunResult{}, nil
	}

	for _, c := range candidates {
		if ctx.Err() != nil {
			return work.RunResult{}, nil
		}
		if err := w.processCandidate(ctx, c); err != nil {
			if ctx.Err() != nil {
				return work.RunResult{}, nil
			}
			w.cooldown[c.id] = time.Now().Add(expiryRetry)
			w.log.Error("could not clean expired upload", "clip", c.id, "err", err)
		}
	}
	if len(candidates) > 0 {
		return work.RunResult{Worked: ctx.Err() == nil}, nil
	}

	// Retry failed clips only after draining all other due uploads, even
	// when a cooldown ends while later batches are still running.
	now := time.Now()
	if !retry.IsZero() && !retry.After(now) {
		maps.DeleteFunc(w.cooldown, func(_ string, at time.Time) bool { return !at.After(now) })
		return work.RunResult{Worked: true}, nil
	}
	var next *time.Time
	if err := w.s.deps.Pool.QueryRow(ctx, expiryNextSQL, cooling).Scan(&next); err != nil {
		return work.RunResult{}, fmt.Errorf("select next upload expiry: %w", err)
	}
	if next != nil && (retry.IsZero() || next.Before(retry)) {
		return work.RunResult{NextRunAt: *next}, nil
	}
	return work.RunResult{NextRunAt: retry}, nil
}

func (w *expiryWorker) processCandidate(ctx context.Context, c expiryCandidate) error {
	// Skip a superseded candidate without waiting for its upload activity.
	due, err := w.s.pendingUploadStillDue(ctx, c.id, c.deadline)
	if err != nil || !due || ctx.Err() != nil {
		return err
	}
	// Grant the same grace period as a completion at this moment.
	return w.s.cleanupPendingUploadCandidate(ctx, c.id, c.deadline, w.s.deps.Config.Limits().UploadTTLSec)
}

// The candidate must still be pending with the exact deadline selected from Postgres.
const pendingCleanupSQL = `status = 'pending' and upload_cleanup_at = $2 and upload_cleanup_at <= now()`

// cleanupPendingUploadCandidate cleans a pending upload whose deadline
// passed, first recovering a complete object whose storage commit outran
// its adoption in the database. Storage IO happens outside any transaction;
// the activity gate stays held, and the adoption repeats the exact deadline
// predicate.
func (s *Service) cleanupPendingUploadCandidate(ctx context.Context, clipID string, deadline time.Time, uploadTTLSec int) error {
	return s.deps.Activity.Exclusive(clipID, func() error {
		due, err := s.pendingUploadStillDue(ctx, clipID, deadline)
		if err != nil || !due {
			return err
		}

		tickets, err := db.Collect(ctx, s.deps.Pool, db.Scan((*Ticket).scanTargets),
			`select `+ticketColumns+` from upload_ticket where target_id = $1 and used_at is null`, clipID)
		if err != nil {
			return fmt.Errorf("select upload tickets: %w", err)
		}
		for _, ticket := range tickets {
			object, exists, err := statObject(s.deps.Storage.Clips, ticket.StorageKey)
			if err != nil {
				return err
			}
			if !exists || !ticket.matches(object) {
				continue
			}
			_, err = s.adoptUpload(ctx, ticket.ID, uploadTTLSec, expectCleanupAt(&deadline))
			return err
		}
		_, err = s.deleteClipRow(ctx, clipID, &deadline)
		return err
	})
}

func (s *Service) pendingUploadStillDue(ctx context.Context, clipID string, selected time.Time) (bool, error) {
	var due bool
	err := s.deps.Pool.QueryRow(ctx, `select exists (select from clip where id = $1 and `+pendingCleanupSQL+`)`, clipID, selected).Scan(&due)
	if err != nil {
		return false, fmt.Errorf("re-read pending upload: %w", err)
	}
	return due, nil
}
