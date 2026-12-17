package clipops

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// ViewFlushInterval is how often the counted views are written, so how long
// a view normally waits before it shows in view_count. A slow or failed
// flush makes it wait longer. The API says a few seconds (recordClipView in
// api/openapi.yaml).
const ViewFlushInterval = 5 * time.Second

// viewFlushTimeout bounds one flush, so a stalled database cannot hold the
// flush lock (and with it shutdown) indefinitely.
const viewFlushTimeout = 10 * time.Second

// Incrementing view_count in the request is a non-HOT update: the column is
// in the top-listing indexes, so every first view rewrote an entry in each
// of the clip table's indexes. The clip_view insert stays in the request and
// decides whether a view counts; the counts gather here per clip and reach
// the table in one statement per interval, so a clip viewed many times in
// an interval is written once.
//
// The deltas are relative (view_count + n), so several server processes on
// one database each flush their own counts and the sums still add up.
//
// The count is best effort. Two things lose a view's count, because the
// clip_view row then exists without it and a repeat no longer counts: a
// process that dies loses the counts it has not written (one interval's, or
// more while flushes were failing), and a view whose insert commits while
// the answer is lost (the database connection breaks, or the request is
// cancelled, before the server reads it) never reaches the batch.
//
// A failed flush puts its batch back for the next tick. One thing can
// therefore count views twice: a flush that Postgres commits while the
// connection breaks before the server reads the answer is written again.
// The map holds at most one entry per clip (an entry needs a committed
// clip_view row, which needs the clip), and while the database is down no
// view commits, so an outage cannot grow it past the number of clips.
//
// Readers of view_count (the getClip ETag, the top and views sorts and
// their keyset cursors) see it lag, normally by up to one interval. None of
// them needs the request's own view: the response to a view carries no count.
type viewCounts struct {
	mu      sync.Mutex
	pending map[string]int64

	// flushMu serializes flushes, so a flush that returns has every count
	// added before it started in the database, even while the timer's
	// flush runs. Never held together with mu across the database call.
	flushMu sync.Mutex

	stop chan struct{}
	done chan struct{}
}

func (v *viewCounts) add(clipID string) {
	v.mu.Lock()
	if v.pending == nil {
		v.pending = make(map[string]int64)
	}
	v.pending[clipID]++
	v.mu.Unlock()
}

// take swaps the pending counts out, so new views go to a fresh map while
// the batch is written.
func (v *viewCounts) take() map[string]int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	batch := v.pending
	v.pending = nil
	return batch
}

// restore merges a batch that failed to flush back into the pending counts.
func (v *viewCounts) restore(batch map[string]int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pending == nil {
		v.pending = batch
		return
	}
	for id, n := range batch {
		v.pending[id] += n
	}
}

// A clip deleted since its view matches no row, and its count is dropped.
// view_count is an integer column: a count stops at its maximum, so one
// full counter cannot fail the statement and with it every other clip's
// views on each tick.
const flushViewsSQL = `
update clip c set view_count = least(c.view_count::int8 + v.n, 2147483647)::int4
from unnest($1::uuid[], $2::int8[]) v(id, n)
where c.id = v.id`

// FlushViews writes the counted views that have not reached view_count
// yet. On error the counts stay pending for the next flush. Tests call it
// to read a count without waiting for the timer.
func (s *Service) FlushViews(ctx context.Context) error {
	v := &s.views
	v.flushMu.Lock()
	defer v.flushMu.Unlock()
	batch := v.take()
	if len(batch) == 0 {
		return nil
	}
	// Ids in order, which makes two processes flushing overlapping clips
	// likely to lock the rows in the same order. Postgres picks the join
	// order, so that is no guarantee: a flush it aborts as a deadlock
	// fails like any other and runs again on the next tick.
	ids := make([]string, 0, len(batch))
	for id := range batch {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	counts := make([]int64, len(ids))
	for i, id := range ids {
		counts[i] = batch[id]
	}
	if _, err := s.Pool.Exec(ctx, flushViewsSQL, ids, counts); err != nil {
		v.restore(batch)
		return fmt.Errorf("flush views of %d clips: %w", len(ids), err)
	}
	return nil
}

// StartViewFlush flushes the counted views every ViewFlushInterval until
// StopViewFlush.
func (s *Service) StartViewFlush(log *slog.Logger) {
	v := &s.views
	v.stop, v.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(v.done)
		ticker := time.NewTicker(ViewFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-v.stop:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), viewFlushTimeout)
				if err := s.FlushViews(ctx); err != nil {
					log.Error("view count flush failed; retrying next tick", "error", err)
				}
				cancel()
			}
		}
	}()
}

// StopViewFlush stops the timer and writes what is pending. Call it after
// the HTTP server has drained and before the pool closes. It also flushes
// when the timer never started.
func (s *Service) StopViewFlush(log *slog.Logger) {
	v := &s.views
	if v.stop != nil {
		close(v.stop)
		<-v.done
		v.stop = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), viewFlushTimeout)
	defer cancel()
	if err := s.FlushViews(ctx); err != nil {
		log.Error("view counts lost at shutdown", "error", err)
	}
}
