package identity

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestDeletionStateSharesOneRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewDeletionState()
		release := make(chan struct{})
		runs := 0
		op := func(ctx context.Context) (bool, error) {
			runs++
			if ctx.Done() != nil {
				t.Error("request cancellation could interrupt deletion")
			}
			<-release
			return true, nil
		}
		for range 3 {
			go func() {
				if ok, err := s.Run(t.Context(), "u", op); err != nil || !ok {
					t.Errorf("shared deletion: %v, %v", ok, err)
				}
			}()
		}
		synctest.Wait()
		if runs != 1 {
			t.Fatalf("started %d deletions", runs)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := s.Run(ctx, "u", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled joiner: %v", err)
		}
		done := s.BeginActivity("other")
		if done == nil {
			t.Fatal("blocked a different account")
		}
		done()
		close(release)
		synctest.Wait()
		if ok, err := s.Run(t.Context(), "u", op); err != nil || !ok || runs != 2 {
			t.Fatal("a later request must start a new deletion")
		}
	})
}

func TestDeletionStateWaitsForActivities(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewDeletionState()
		first, second := s.BeginActivity("u"), s.BeginActivity("u")
		ran := false
		go func() {
			_, _ = s.Run(t.Context(), "u", func(context.Context) (bool, error) {
				ran = true
				return true, nil
			})
		}()
		synctest.Wait()
		first()
		synctest.Wait()
		if ran || s.BeginActivity("u") != nil {
			t.Fatal("deletion must wait for all activities and refuse new ones")
		}
		second()
		synctest.Wait()
		if !ran {
			t.Fatal("deletion never ran")
		}
	})
}
