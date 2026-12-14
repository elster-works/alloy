package work

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSerialWorkerDrainsWakesAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var pending, ran, failures atomic.Int32
		pending.Store(3)
		next := time.Now().Add(time.Minute)
		w := NewSerialWorker(SerialWorkerOptions{
			ReconcileInterval: time.Hour,
			ErrorRetry:        5 * time.Second,
			RunOne: func(context.Context) (RunResult, error) {
				switch pending.Load() {
				case -1:
					pending.Store(1)
					return RunResult{}, errors.New("store down")
				case 0:
					if time.Now().Before(next) {
						return RunResult{NextRunAt: next}, nil
					}
					return RunResult{}, nil
				}
				pending.Add(-1)
				ran.Add(1)
				return RunResult{Worked: true}, nil
			},
			OnError: func(error) { failures.Add(1) },
		})
		check := func(wantRuns, wantFailures int32) {
			t.Helper()
			synctest.Wait()
			if ran.Load() != wantRuns || failures.Load() != wantFailures {
				t.Fatalf("got %d runs and %d failures, want %d and %d", ran.Load(), failures.Load(), wantRuns, wantFailures)
			}
		}
		w.Start()
		w.Start()
		check(3, 0)
		pending.Store(2)
		w.Wake()
		check(5, 0)

		pending.Store(-1)
		w.Wake()
		check(5, 1)
		time.Sleep(5*time.Second - time.Nanosecond)
		check(5, 1)
		time.Sleep(time.Nanosecond)
		check(6, 1)

		// Let the worker find more work at its own deadline, without a wake.
		pending.Store(1)
		time.Sleep(time.Until(next) - time.Nanosecond)
		check(6, 1)
		time.Sleep(time.Nanosecond)
		check(7, 1)

		w.Stop()
		w.Stop()
		pending.Store(1)
		w.Wake()
		check(7, 1)
	})
}

func TestWorkerWithoutPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var runs atomic.Int32
		w := NewSerialWorker(SerialWorkerOptions{
			ErrorRetry: time.Second,
			RunOne: func(context.Context) (RunResult, error) {
				switch runs.Add(1) {
				case 1:
					return RunResult{}, errors.New("connection lost")
				case 2:
					return RunResult{NextRunAt: time.Now().Add(time.Second)}, nil
				}
				return RunResult{}, nil
			},
		})
		w.Start()
		defer w.Stop()
		check := func(after time.Duration, want int32) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if got := runs.Load(); got != want {
				t.Fatalf("after %v: got %d calls, want %d", after, got, want)
			}
		}
		check(time.Hour, 0)
		w.Wake()
		check(0, 1)
		check(time.Second, 2)
		check(time.Hour, 3)
	})
}
