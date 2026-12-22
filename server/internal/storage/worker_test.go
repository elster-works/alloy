package storage

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestWorkerStartStop(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()

	// Stop before Start and a second Start are no-ops.
	s.Deletions.Stop()
	testutil.NoError(t, s.Deletions.Start(ctx))
	testutil.NoError(t, s.Deletions.Start(ctx))

	keys := []string{"aa/bb/x/a.mp4", "aa/bb/x/b.mp4", "aa/bb/y/c.mp4"}
	for _, key := range keys {
		putObject(t, s.Clips, key)
	}
	// Enqueued in a transaction, woken after the commit, the way producers
	// do it.
	err := db.Tx(ctx, pool, func(tx pgx.Tx) error {
		for _, key := range keys {
			if _, err := EnqueueDeletion(ctx, tx, DeletionInput{Namespace: NamespaceClips, Key: key, Reason: "r", Source: DeletionSource{Type: "t"}}); err != nil {
				return err
			}
		}
		return nil
	})
	testutil.NoError(t, err)
	s.Deletions.Wake()

	waitEmpty := func() {
		t.Helper()
		testutil.Eventually(t, 10*time.Second, "the deletion worker to drain its ledger", func() (bool, string) {
			return ledgerCount(t, pool) == 0, "pending deletions"
		})
	}
	waitEmpty()
	for _, key := range keys {
		if exists(t, s.Clips, key) {
			t.Fatalf("%s survives", key)
		}
	}

	// Wakes racing a stop are harmless.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			s.Deletions.Wake()
		}
	}()
	s.Deletions.Stop()
	<-done
	s.Deletions.Stop()

	// A stopped worker leaves new work alone; a restart picks it up.
	putObject(t, s.Clips, "aa/bb/z/d.mp4")
	testutil.NoError(t, s.EnqueueDeletions(ctx, []DeletionInput{{Namespace: NamespaceClips, Key: "aa/bb/z/d.mp4", Reason: "r", Source: DeletionSource{Type: "t"}}}))
	time.Sleep(50 * time.Millisecond)
	if ledgerCount(t, pool) != 1 {
		t.Fatal("stopped worker ran")
	}
	testutil.NoError(t, s.Deletions.Start(ctx))
	defer s.Deletions.Stop()
	waitEmpty()
}

func TestWorkerStartFailsWithoutLedger(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	testutil.Exec(t, pool, `drop table storage_deletion`)
	if err := s.Deletions.Start(ctx); err == nil {
		s.Deletions.Stop()
		t.Fatal("Start succeeded without the ledger table")
	}
	s.Deletions.Stop()
}

func TestQuota(t *testing.T) {
	t.Parallel()
	_, pool := newTestStorage(t)
	ctx := context.Background()
	alice := testutil.CreateUser(t, pool, testutil.UserOptions{})
	bob := testutil.CreateUser(t, pool, testutil.UserOptions{})
	carol := testutil.CreateUser(t, pool, testutil.UserOptions{})

	insertClip(t, pool, alice.ID, map[string]any{"source_size_bytes": int64(100), "status": "ready"})
	insertClip(t, pool, alice.ID, map[string]any{"source_size_bytes": int64(40), "status": "pending"})
	insertClip(t, pool, alice.ID, map[string]any{"source_size_bytes": int64(1000), "status": "failed"})
	// A failed clip that kept its source or still owns its upload counts.
	insertClip(t, pool, alice.ID, map[string]any{"source_size_bytes": int64(3), "status": "failed", "source_key": "aa/bb/source.mp4"})
	failedWithUpload := insertClip(t, pool, alice.ID, map[string]any{"source_size_bytes": int64(7), "status": "failed"})
	testutil.Exec(t, pool,
		`insert into upload_ticket (owner_id, target_id, storage_key, content_type, expected_bytes, expires_at)
		 values ($1, $2, 'uploads/x/y/source.mp4', 'video/mp4', 7, now() + interval '1 hour')`,
		alice.ID, failedWithUpload)
	insertClip(t, pool, bob.ID, map[string]any{"source_size_bytes": int64(5), "status": "processing"})
	insertClip(t, pool, bob.ID, map[string]any{"status": "pending"})

	used, err := SourceStorageUsedBytes(ctx, pool, alice.ID)
	if err != nil || used != 150 {
		t.Fatalf("alice used = %d, %v", used, err)
	}
	usage, err := SourceStorageUsedBytesByUserIDs(ctx, pool, []string{alice.ID, bob.ID, carol.ID})
	if err != nil || len(usage) != 2 || usage[alice.ID] != 150 || usage[bob.ID] != 5 {
		t.Fatalf("usage = %v, %v", usage, err)
	}
	if usage, err := SourceStorageUsedBytesByUserIDs(ctx, pool, nil); err != nil || len(usage) != 0 {
		t.Fatalf("empty usage = %v, %v", usage, err)
	}

	testutil.Exec(t, pool, `update "user" set storage_quota_mode = 'limit', storage_quota_bytes = 153 where id = $1`, alice.ID)
	err = db.Tx(ctx, pool, func(tx pgx.Tx) error {
		state, err := LockedQuotaState(ctx, tx, alice.ID, nil)
		if err != nil {
			return err
		}
		if state.QuotaBytes == nil || *state.QuotaBytes != 153 || state.UsedBytes != 150 {
			t.Errorf("alice state = %+v", state)
		}
		// Replacing the pending source frees its 40 bytes.
		for _, reserved := range []int64{0, 40} {
			if UploadWouldExceedQuota(*state.QuotaBytes, state.UsedBytes, reserved+3, reserved) ||
				!UploadWouldExceedQuota(*state.QuotaBytes, state.UsedBytes, reserved+4, reserved) {
				t.Errorf("wrong quota boundary with %d bytes reserved", reserved)
			}
		}

		// The row is locked: another transaction cannot take it now.
		if _, err := tx.Exec(ctx, `set local lock_timeout = '1ms'`); err != nil {
			return err
		}
		other, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer other.Rollback(ctx) //nolint:errcheck
		if _, err := other.Exec(ctx, `set local lock_timeout = '50ms'`); err != nil {
			return err
		}
		_, err = other.Exec(ctx, `select 1 from "user" where id = $1 for update`, alice.ID)
		if db.ErrorCode(err) != db.CodeLockNotAvailable {
			t.Errorf("concurrent lock = %v, want lock timeout", err)
		}
		return nil
	})
	testutil.NoError(t, err)

	// Over the quota, a source may still give way to one that is no larger.
	if ReplacementWouldExceedQuota(10, 20, 5, 5) || !ReplacementWouldExceedQuota(10, 20, 6, 5) || ReplacementWouldExceedQuota(10, 9, 6, 5) {
		t.Error("wrong quota boundary for a replaced source")
	}
	if UploadWouldExceedQuota(0, 0, 0, 0) || !UploadWouldExceedQuota(0, 0, 1, 0) {
		t.Error("zero quota should only allow zero bytes")
	}
	state, err := LockedQuotaState(ctx, pool, bob.ID, nil)
	if err != nil || state.QuotaBytes != nil || state.UsedBytes != 5 {
		t.Fatalf("bob state = %+v, %v", state, err)
	}
}
