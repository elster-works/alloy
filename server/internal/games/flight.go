package games

import (
	"context"
	"sync"
)

// flight merges concurrent calls for the same key into one: the first caller
// starts fn in its own goroutine and every caller, the first included, waits
// for that result or for its own context, whichever comes first. A caller
// that gives up does not cancel the shared call, so one impatient request
// cannot fail the others waiting on it.
type flight[K comparable, V any] struct {
	mu      sync.Mutex
	pending map[K]*flightCall[V]
	running sync.WaitGroup
}

type flightCall[V any] struct {
	done  chan struct{}
	value V
	err   error
}

// do runs fn for key unless a call for key is already running, and waits.
// fn receives a context detached from the caller's cancellation; it must
// bound its own duration.
func (f *flight[K, V]) do(ctx context.Context, key K, fn func(context.Context) (V, error)) (V, error) {
	f.mu.Lock()
	if f.pending == nil {
		f.pending = make(map[K]*flightCall[V])
	}
	call, ok := f.pending[key]
	if !ok {
		call = &flightCall[V]{done: make(chan struct{})}
		f.pending[key] = call
		detached := context.WithoutCancel(ctx)
		f.running.Go(func() {
			defer func() {
				f.mu.Lock()
				delete(f.pending, key)
				f.mu.Unlock()
				close(call.done)
			}()
			call.value, call.err = fn(detached)
		})
	}
	f.mu.Unlock()

	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}
