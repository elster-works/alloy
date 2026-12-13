package uploads

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/storage"
)

func TestDeadlineRules(t *testing.T) {
	now := time.Now()
	past, future := now.Add(-time.Second), now.Add(time.Second)
	unused := ticketState{ExpiresAt: future}
	expiredUnused := ticketState{ExpiresAt: past}
	used := ticketState{ExpiresAt: past, UsedAt: &past}
	exact := storage.Info{Size: 10, ContentType: "video/mp4"}
	short := storage.Info{Size: 9, ContentType: "video/mp4"}

	tests := []struct {
		name    string
		ticket  ticketState
		object  storage.Info
		cleanup *time.Time
		want    finalizationAction
	}{
		{"exact bytes recover an unused ticket", expiredUnused, exact, &past, finalizeRecover},
		{"unused ticket in its window", unused, short, &future, finalizeUsable},
		{"unused ticket past expiry", expiredUnused, short, &future, finalizeExpired},
		{"used ticket in the extended window", used, exact, &future, finalizeUsable},
		{"used ticket gets no second grace", used, exact, &past, finalizeExpired},
		{"used ticket without a deadline", used, exact, nil, finalizeExpired},
	}
	for _, tt := range tests {
		if got := pendingUploadFinalizationAction(tt.ticket, 10, "video/mp4", tt.object, tt.cleanup, now); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}

	if !uploadTicketCanAcceptBytes(unused, now) || uploadTicketCanAcceptBytes(expiredUnused, now) || uploadTicketCanAcceptBytes(used, now) {
		t.Error("uploadTicketCanAcceptBytes")
	}
	if completedUploadMatches(storage.Info{Size: 10, ContentType: "image/png"}, 10, "video/mp4") {
		t.Error("type mismatch matched")
	}
	if !pendingUploadCleanupStillDue(past, &past, true) || pendingUploadCleanupStillDue(past, &future, true) ||
		pendingUploadCleanupStillDue(past, &past, false) || pendingUploadCleanupStillDue(past, nil, true) {
		t.Error("pendingUploadCleanupStillDue")
	}
	if !completedUploadPersistenceSatisfied(true, nil, false) || completedUploadPersistenceSatisfied(false, nil, true) ||
		!completedUploadPersistenceSatisfied(false, &past, true) {
		t.Error("completedUploadPersistenceSatisfied")
	}
	if got := completedUploadDeadline(now, 900); !got.Equal(now.Add(900 * time.Second)) {
		t.Errorf("completedUploadDeadline = %v", got)
	}
}

func TestStagedKeys(t *testing.T) {
	id := "6f1c6f43-6c1d-4e83-9d43-6f6a5b6c7d8e"
	if got := StagedSourceKey(id, "image/webp", "a"); got != "uploads/"+id+"/a/source.webp" {
		t.Errorf("StagedSourceKey = %s", got)
	}
	if got := storage.ContentType(StagedSourceKey(id, media.ContentTypeMP4, "a")); got != media.ContentTypeMP4 {
		t.Errorf("staged mp4 reads back as %s", got)
	}
	thumb := storage.RunScopedThumbKey(id, "12345678-9abc-4def-8000-000000000000")
	if thumb != storage.ClipAssetDir(id)+"/thumb-123456789abc.jpg" || storage.ClipKeyNamespace(thumb) != storage.NamespaceThumbnails {
		t.Errorf("thumb key = %s", thumb)
	}
	if storage.ClipKeyNamespace(storage.RunScopedSourceKey(id, "x")) != storage.NamespaceClips {
		t.Error("source key namespace")
	}

}

func TestInitiateValidateDefaults(t *testing.T) {
	limits := config.UploadLimits{ScreenshotMaxBytes: 100, ScreenshotMaxPixels: 1000}
	var req InitiateRequest
	req.ContentType.Set, req.ContentType.Value = true, "image/png"
	req.SizeBytes.Set, req.SizeBytes.Value = true, 100
	req.Title.Set, req.Title.Value = true, "\u0085 shot \n"
	req.Description.Set, req.Description.Value = true, " a "
	in, err := req.Validate(limits)
	if err != nil {
		t.Fatal(err)
	}
	if in.Title != "shot" || in.Privacy != "public" || in.Description == nil || *in.Description != "a" || !in.IsImage() {
		t.Fatalf("in = %+v", in)
	}
	req.SizeBytes.Value = 101
	if _, err := req.Validate(limits); err == nil {
		t.Fatal("oversized screenshot accepted")
	}
}

// TestUploadActivity checks the gate: part writes share it, an exclusive
// holder waits for them and keeps new ones out, and entries are released.
func TestUploadActivity(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	const clip = "c"
	var inShared, maxShared atomic.Int32
	var exclusive atomic.Bool
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s.WithUploadActivity(ctx, clip, func() error { //nolint:errcheck
				if exclusive.Load() {
					t.Error("shared holder ran during an exclusive one")
				}
				n := inShared.Add(1)
				for {
					m := maxShared.Load()
					if n <= m || maxShared.CompareAndSwap(m, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				inShared.Add(-1)
				return nil
			})
		})
		wg.Go(func() {
			s.WithUploadActivityStopped(ctx, clip, func() error { //nolint:errcheck
				if !exclusive.CompareAndSwap(false, true) {
					t.Error("two exclusive holders")
				}
				if inShared.Load() != 0 {
					t.Error("exclusive holder ran during a shared one")
				}
				time.Sleep(time.Millisecond)
				exclusive.Store(false)
				return nil
			})
		})
	}
	wg.Wait()
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	if len(s.activity.locks) != 0 {
		t.Fatalf("%d gate entries leaked", len(s.activity.locks))
	}
}
