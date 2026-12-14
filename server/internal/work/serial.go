// Package work holds the scheduling primitives the background subsystems
// share. Durable state always lives in Postgres; these only decide when to
// look at it.
package work

import (
	"context"
	"sync"
	"time"
)

// RunResult is what one step of a SerialWorker reports.
type RunResult struct {
	// Worked means the step did something and should run again at once.
	Worked bool
	// NextRunAt, when Worked is false, is when the next piece of work
	// becomes due. Zero means nothing is scheduled.
	NextRunAt time.Time
}

// SerialWorkerOptions configures a SerialWorker.
type SerialWorkerOptions struct {
	// ReconcileInterval bounds how long the worker sleeps when nothing is
	// scheduled. It covers restarts and wake-ups lost between a committing
	// transaction and this process. Zero disables polling, including the
	// initial drain. Such workers wait for their first Wake.
	ReconcileInterval time.Duration
	// ErrorRetry is the pause after RunOne fails. Zero means
	// ReconcileInterval. When both are zero, only Wake retries.
	ErrorRetry time.Duration
	// RunOne performs at most one unit of work. Its context is cancelled by
	// Stop.
	RunOne func(ctx context.Context) (RunResult, error)
	// OnError receives RunOne failures other than cancellation.
	OnError func(err error)
}

// SerialWorker drains database-backed work one unit at a time.
//
// The database row owns durability; the worker only removes polling latency.
// Wake makes it look immediately; a wake that arrives during a drain is
// remembered and triggers another pass right after. Otherwise it sleeps until
// the next deadline RunOne reported, at most ReconcileInterval.
type SerialWorker struct {
	opts SerialWorkerOptions

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	wake   chan struct{}
}

// NewSerialWorker builds a stopped worker.
func NewSerialWorker(opts SerialWorkerOptions) *SerialWorker {
	if opts.ErrorRetry <= 0 {
		opts.ErrorRetry = opts.ReconcileInterval
	}
	return &SerialWorker{opts: opts, wake: make(chan struct{}, 1)}
}

// Start begins draining. It is a no-op on a running worker.
func (w *SerialWorker) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.done = make(chan struct{})
	go w.loop(ctx, w.done)
}

// Wake asks a running worker to look for work now.
func (w *SerialWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Stop cancels the active step and waits for it to return.
func (w *SerialWorker) Stop() {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.cancel, w.done = nil, nil
	w.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

func (w *SerialWorker) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	timer := time.NewTimer(0)
	defer timer.Stop()
	if w.opts.ReconcileInterval == 0 {
		timer.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-timer.C:
		}

		next, err := w.drain(ctx)
		if ctx.Err() != nil {
			return
		}
		delay := w.opts.ReconcileInterval
		if err != nil {
			if w.opts.OnError != nil {
				w.opts.OnError(err)
			}
			delay = w.opts.ErrorRetry
		}
		switch {
		case !next.IsZero() && (delay == 0 || time.Until(next) < delay):
			timer.Reset(time.Until(next))
		case delay > 0:
			timer.Reset(delay)
		default:
			timer.Stop()
		}
	}
}

func (w *SerialWorker) drain(ctx context.Context) (time.Time, error) {
	for ctx.Err() == nil {
		result, err := w.opts.RunOne(ctx)
		if err != nil {
			return time.Time{}, err
		}
		if !result.Worked {
			return result.NextRunAt, nil
		}
	}
	return time.Time{}, nil
}
