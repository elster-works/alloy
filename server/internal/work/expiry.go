package work

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
)

// NewExpiryWorker prunes sessions and sign-in challenges in bounded batches.
// Readers already reject expired rows. The worker only bounds table growth.
func NewExpiryWorker(q db.Querier, table string, reconcile time.Duration, onError func(error)) *SerialWorker {
	const batch = 500
	name := pgx.Identifier{table}.Sanitize()
	prune := `delete from ` + name + ` where id in (
		select id from ` + name + ` where expires_at <= now() order by expires_at, id limit $1)`
	earliest := `select min(expires_at) from ` + name
	return NewSerialWorker(SerialWorkerOptions{
		ReconcileInterval: reconcile,
		ErrorRetry:        5 * time.Second,
		OnError:           onError,
		RunOne: func(ctx context.Context) (RunResult, error) {
			tag, err := q.Exec(ctx, prune, batch)
			if err != nil {
				return RunResult{}, err
			}
			if tag.RowsAffected() == batch {
				return RunResult{Worked: true}, nil
			}
			var next *time.Time
			if err := q.QueryRow(ctx, earliest).Scan(&next); err != nil || next == nil {
				return RunResult{}, err
			}
			return RunResult{NextRunAt: *next}, nil
		},
	})
}
