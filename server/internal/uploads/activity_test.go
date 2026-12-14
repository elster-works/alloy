package uploads

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadActivity(t *testing.T) {
	var gate Activity
	var wg sync.WaitGroup
	var active atomic.Int32
	entered, release := make(chan struct{}, 2), make(chan struct{})
	for range 2 {
		wg.Go(func() {
			_ = gate.withLock("clip", true, func() error {
				active.Add(1)
				entered <- struct{}{}
				<-release
				active.Add(-1)
				return nil
			})
		})
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("part writes cannot run together")
		}
	}

	// Competing exclusive operations must run alone after both parts finish.
	for range 8 {
		wg.Go(func() {
			_ = gate.Exclusive("clip", func() error {
				if active.Add(1) != 1 {
					t.Error("exclusive operation overlapped a part or another writer")
				}
				runtime.Gosched()
				active.Add(-1)
				return nil
			})
		})
	}
	close(release)
	wg.Wait()
	if len(gate.locks) != 0 {
		t.Fatal("upload lock leaked")
	}
}
