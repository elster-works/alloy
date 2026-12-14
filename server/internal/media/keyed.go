package media

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// ErrBusy is returned when a bounded media job queue is full: KeyedWork.Do's,
// or the image limiter's in front of every image job (see imagelimit.go).
// It is a temporary refusal; handlers answer it with a retryable status.
var ErrBusy = errors.New("too many media jobs are waiting")

// KeyedWork bounds media jobs that requests start directly, such as the
// poster route's frame grabs. The media queue bounds its own runs; work a
// request starts needs a ceiling too, or a burst of requests starts one
// ffmpeg each.
//
//   - At most concurrency jobs run at once and up to maxWaiting more wait.
//     Beyond that Do fails at once with ErrBusy, so no backlog builds up.
//   - Concurrent calls with one key share a single run and its result.
//   - A caller whose context ends stops waiting at once. The run is
//     cancelled when its last caller leaves, so a dropped request stops its
//     ffmpeg unless another request still wants the same result.
type KeyedWork[T any] struct {
	concurrency int
	maxWaiting  int

	mu      sync.Mutex
	running int
	waiting []*keyedRun[T]
	runs    map[string]*keyedRun[T]
}

type keyedRun[T any] struct {
	key     string
	ctx     context.Context
	cancel  context.CancelFunc
	job     func(context.Context) (T, error)
	callers int
	done    chan struct{}
	value   T
	err     error
}

// NewKeyedWork builds a runner.
func NewKeyedWork[T any](concurrency, maxWaiting int) *KeyedWork[T] {
	return &KeyedWork[T]{
		concurrency: max(1, concurrency),
		maxWaiting:  max(0, maxWaiting),
		runs:        map[string]*keyedRun[T]{},
	}
}

// Do runs job under key, or joins the run already in progress for key. The
// job's context is cancelled when every caller has left.
func (w *KeyedWork[T]) Do(ctx context.Context, key string, job func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	w.mu.Lock()
	run := w.runs[key]
	if run == nil {
		if w.running == w.concurrency && len(w.waiting) == w.maxWaiting {
			w.mu.Unlock()
			return zero, ErrBusy
		}
		jobCtx, cancel := context.WithCancel(context.Background())
		run = &keyedRun[T]{key: key, ctx: jobCtx, cancel: cancel, job: job, done: make(chan struct{})}
		w.runs[key] = run
		if w.running < w.concurrency {
			w.running++
			go w.exec(run)
		} else {
			w.waiting = append(w.waiting, run)
		}
	}
	run.callers++
	w.mu.Unlock()

	select {
	case <-run.done:
		return run.value, run.err
	case <-ctx.Done():
		w.mu.Lock()
		run.callers--
		if run.callers == 0 && w.runs[key] == run {
			// Remove it before the next caller can join a cancelled job.
			delete(w.runs, key)
			if i := slices.Index(w.waiting, run); i >= 0 {
				w.waiting = slices.Delete(w.waiting, i, i+1)
			}
			run.cancel()
		}
		w.mu.Unlock()
		return zero, ctx.Err()
	}
}

func (w *KeyedWork[T]) exec(run *keyedRun[T]) {
	defer run.cancel()
	run.err = run.ctx.Err()
	if run.err == nil {
		run.value, run.err = run.job(run.ctx)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	// An abandoned job may already have a replacement under the same key.
	if w.runs[run.key] == run {
		delete(w.runs, run.key)
	}
	close(run.done)
	if len(w.waiting) == 0 {
		w.running--
		return
	}
	next := w.waiting[0]
	w.waiting = slices.Delete(w.waiting, 0, 1)
	go w.exec(next)
}
