package storage

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/work"
)

const (
	deletionReconcileInterval = time.Minute
	deletionErrorRetry        = 5 * time.Second
	// lastErrorLimit bounds a stored failure, in characters.
	lastErrorLimit = 500
)

type pendingDeletion struct {
	id          string
	namespace   Namespace
	key         string
	abortUpload bool
	source      DeletionSource
	nextAttempt time.Time
	attempts    int
	revision    int
}

// DeletionWorker drains the storage_deletion ledger, one object at a time.
// The ledger row is the source of truth across restarts; Wake only removes
// latency.
type DeletionWorker struct {
	storage *Storage
	pool    *pgxpool.Pool
	log     *slog.Logger
	worker  *work.SerialWorker

	mu      sync.Mutex
	started bool
}

func newDeletionWorker(storage *Storage, pool *pgxpool.Pool, log *slog.Logger) *DeletionWorker {
	w := &DeletionWorker{storage: storage, pool: pool, log: log}
	w.worker = work.NewSerialWorker(work.SerialWorkerOptions{
		ReconcileInterval: deletionReconcileInterval,
		ErrorRetry:        deletionErrorRetry,
		RunOne:            w.runOne,
		OnError: func(err error) {
			log.Error("storage deletion coordinator failed", "err", err)
		},
	})
	return w
}

// Start verifies the ledger table exists, so a deployment with a missing
// migration fails before the listener opens, then starts the worker. Its
// immediate first pass recovers everything that came due while the process
// was down.
func (w *DeletionWorker) Start(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started {
		return nil
	}
	rows, err := w.pool.Query(ctx, `select id from storage_deletion limit 1`)
	if err != nil {
		return fmt.Errorf("probe storage_deletion: %w", err)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("probe storage_deletion: %w", err)
	}
	w.worker.Start()
	w.started = true
	return nil
}

// Wake asks the worker to look for due deletions now. Call it after the
// transaction that enqueued them commits.
func (w *DeletionWorker) Wake() {
	w.worker.Wake()
}

// Stop cancels the deletion in progress and waits for the worker to exit.
// An interrupted deletion stays in the ledger for the next start.
func (w *DeletionWorker) Stop() {
	w.mu.Lock()
	started := w.started
	w.started = false
	w.mu.Unlock()
	if started {
		w.worker.Stop()
	}
}

func (w *DeletionWorker) runOne(ctx context.Context) (work.RunResult, error) {
	row, found, err := w.selectNext(ctx)
	if err != nil || !found {
		return work.RunResult{}, err
	}
	return w.process(ctx, row)
}

func (w *DeletionWorker) process(ctx context.Context, row pendingDeletion) (work.RunResult, error) {
	attemptedAt := time.Now()
	if row.nextAttempt.After(attemptedAt) {
		return work.RunResult{NextRunAt: row.nextAttempt}, nil
	}
	err := w.attempt(ctx, row, attemptedAt)
	if err == nil {
		return work.RunResult{Worked: true}, nil
	}
	if ctx.Err() != nil {
		return work.RunResult{NextRunAt: row.nextAttempt}, nil
	}
	recorded, recordErr := w.recordFailure(ctx, row, err.Error(), attemptedAt)
	if recordErr != nil {
		return work.RunResult{}, recordErr
	}
	if recorded {
		w.log.Warn("could not delete object; retry remains durable",
			"namespace", string(row.namespace), "key", row.key, "err", err)
	}
	return work.RunResult{Worked: true}, nil
}

// attempt runs one deletion and settles its ledger row. Failures of the
// settling writes count as failures of the attempt.
func (w *DeletionWorker) attempt(ctx context.Context, row pendingDeletion, attemptedAt time.Time) error {
	done, err := w.storage.runDeletion(ctx, w.pool, row)
	if err != nil {
		return err
	}
	if !done {
		_, err = w.pool.Exec(ctx,
			`update storage_deletion set next_attempt_at = $3, updated_at = $4
			 where id = $1 and revision = $2`,
			row.id, row.revision, attemptedAt.Add(LiveReferenceRecheck), attemptedAt)
	} else {
		_, err = w.pool.Exec(ctx,
			`delete from storage_deletion where id = $1 and revision = $2`,
			row.id, row.revision)
	}
	return err
}

func (w *DeletionWorker) selectNext(ctx context.Context) (pendingDeletion, bool, error) {
	var row pendingDeletion
	err := w.pool.QueryRow(ctx,
		`select id, namespace, storage_key, abort_upload, source_type, coalesce(source_id, ''),
			next_attempt_at, attempts, revision
		 from storage_deletion
		 order by next_attempt_at, created_at
		 limit 1`,
	).Scan(&row.id, &row.namespace, &row.key, &row.abortUpload, &row.source.Type, &row.source.ID,
		&row.nextAttempt, &row.attempts, &row.revision)
	if db.IsNoRows(err) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("select next storage deletion: %w", err)
	}
	return row, true, nil
}

// recordFailure schedules the retry of the exact revision that failed. A
// producer that re-enqueued the object meanwhile owns the row now, and its
// deadline stands.
func (w *DeletionWorker) recordFailure(ctx context.Context, row pendingDeletion, message string, attemptedAt time.Time) (bool, error) {
	tag, err := w.pool.Exec(ctx,
		`update storage_deletion
		 set attempts = attempts + 1, last_error = $3, next_attempt_at = $4, updated_at = $5
		 where id = $1 and revision = $2`,
		row.id, row.revision, db.CleanText(message, lastErrorLimit), retryAt(row.attempts, attemptedAt), attemptedAt)
	if err != nil {
		return false, fmt.Errorf("record storage deletion failure: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// runDeletion reports whether the intent is complete. A live reference
// keeps it pending. Retrying after a crash is safe if the object is gone.
func (s *Storage) runDeletion(ctx context.Context, q db.Querier, row pendingDeletion) (done bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// A writer or media run may still attach the object to a row.
	if s.writeActiveForDeletion(row.namespace, row.key) {
		return false, nil
	}
	ref, err := checkReference(ctx, q, row.namespace, row.key, row.source)
	if err != nil {
		return false, err
	}
	if ref != referenceNone {
		// An adopted reservation is complete even if its writer never
		// learned whether the commit succeeded. Keep the object itself.
		return ref == referenceRow && row.source.Type == SourcePrewrite, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	store := s.Store(row.namespace)
	if row.abortUpload {
		if err := store.AbortUpload(row.key); err != nil {
			return false, err
		}
		// The abort is idempotent on its own. If shutdown arrived while it
		// ran, leave the row for the next start rather than begin a delete.
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	// Derived objects go first, so a retry after a crash in between still
	// finds the key that names them. A thumbnail's variants exist only for
	// it.
	if row.namespace == NamespaceThumbnails {
		for _, key := range ThumbnailVariantKeys(row.key) {
			if err := store.Delete(key); err != nil {
				return false, err
			}
		}
	}
	err = store.Delete(row.key)
	return err == nil, err
}

// writeActiveForDeletion: a thumbnail's variants are written under the
// thumbnail's own reservation and fence, so a variant also waits on writes
// to its thumbnail.
func (s *Storage) writeActiveForDeletion(namespace Namespace, key string) bool {
	if s.WriteActive(namespace, key) {
		return true
	}
	if namespace == NamespaceThumbnails {
		if base, ok := ThumbnailVariantBase(key); ok {
			return s.WriteActive(namespace, base)
		}
	}
	return false
}
