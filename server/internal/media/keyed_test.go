package media

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
)

func TestKeyedWorkBoundsConcurrencyAndWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := NewKeyedWork[string](2, 2)
		first, second := make(chan struct{}), make(chan struct{})
		var started []string
		submit := func(ctx context.Context, key string, wantErr error) {
			go func() {
				got, err := w.Do(ctx, key, func(context.Context) (string, error) {
					started = append(started, key)
					switch key {
					case "first":
						<-first
					case "second":
						<-second
					}
					return key, nil
				})
				if !errors.Is(err, wantErr) || err == nil && got != key {
					t.Errorf("%s returned %q, %v (want error %v)", key, got, err, wantErr)
				}
			}()
			synctest.Wait()
		}
		ctx := t.Context()
		submit(ctx, "first", nil)
		submit(ctx, "second", nil)
		waiter, cancel := context.WithCancel(ctx)
		submit(waiter, "abandoned", context.Canceled)
		submit(ctx, "third", nil)
		submit(ctx, "busy", ErrBusy)
		// Joining a running or queued key must work even when full.
		for range 4 {
			submit(ctx, "first", nil)
			submit(ctx, "third", nil)
		}
		cancel()
		synctest.Wait()
		submit(ctx, "fourth", nil)
		if !slices.Equal(started, []string{"first", "second"}) {
			t.Fatalf("started before release: %v", started)
		}
		close(first)
		synctest.Wait()
		if !slices.Equal(started, []string{"first", "second", "third", "fourth"}) {
			t.Fatalf("expected one job per key in queue order: %v", started)
		}
		close(second)
		synctest.Wait()
		if len(w.runs) != 0 || w.running != 0 || len(w.waiting) != 0 {
			t.Fatal("queue did not drain")
		}
	})
}

func TestKeyedWorkCancelsWhenLastCallerLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := NewKeyedWork[int](1, 1)
		var running context.Context
		finish := make(chan struct{})
		join := func() context.CancelFunc {
			ctx, cancel := context.WithCancel(t.Context())
			go func() {
				_, err := w.Do(ctx, "k", func(ctx context.Context) (int, error) {
					running = ctx
					<-ctx.Done()
					<-finish
					return 0, ctx.Err()
				})
				if !errors.Is(err, context.Canceled) {
					t.Errorf("caller returned %v", err)
				}
			}()
			synctest.Wait()
			return cancel
		}
		first, second := join(), join()
		first()
		synctest.Wait()
		if running == nil || running.Err() != nil {
			t.Fatal("shared job did not survive its first caller")
		}
		second()
		synctest.Wait()
		if running.Err() == nil {
			t.Fatal("last caller left the job running")
		}
		// Reuse the key while its cancelled predecessor is still unwinding.
		go func() {
			got, err := w.Do(t.Context(), "k", func(context.Context) (int, error) { return 7, nil })
			if got != 7 || err != nil {
				t.Errorf("retry got %d, %v", got, err)
			}
		}()
		synctest.Wait()
		close(finish)
		synctest.Wait()
	})
}
