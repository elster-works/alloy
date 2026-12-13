package uploads

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// stopMedia is a MediaQueue that only records which clips it stopped.
type stopMedia struct {
	mu      sync.Mutex
	stopped []string
}

func (m *stopMedia) RequestClipMedia(context.Context, pgx.Tx, string, bool) (bool, error) {
	return true, nil
}

func (m *stopMedia) WakeClipMediaWorker() {}

func (m *stopMedia) WithClipMediaStopped(_ context.Context, clipID string, fn func() error) error {
	m.mu.Lock()
	m.stopped = append(m.stopped, clipID)
	m.mu.Unlock()
	return fn()
}

func TestDeleteClipRowAndAssetsOptions(t *testing.T) {
	url := testutil.DatabaseURL(t)
	pool := testutil.DB(t)
	log := logx.Discard()
	st, err := storage.New(testutil.Env(t, url, nil).Storage, pool, log)
	if err != nil {
		t.Fatal(err)
	}
	media := &stopMedia{}
	s := New(Options{Pool: pool, Storage: st, Hub: clips.NewHub(pool, log), Media: media, Logger: log})
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	newClip := func(status string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `
			insert into clip (author_id, title, status, privacy, source_key, source_content_type)
			values ($1, 'c', $2, 'public', 'x/source.mp4', 'video/mp4') returning id`, author.ID, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exists := func(id string) bool {
		t.Helper()
		return clipExists(t, pool, id)
	}

	// Scheduled cleanup re-checks status after the lock.
	ready := newClip(clips.StatusReady)
	if ok, err := s.DeleteClipRowAndAssets(ctx, ready, DeleteOptions{ExpectedStatus: clips.StatusPending}); err != nil || ok || !exists(ready) {
		t.Fatalf("status mismatch deleted: ok=%v err=%v", ok, err)
	}

	// ...and that the upload deadline it selected is still the one, and due.
	pending := newClip(clips.StatusPending)
	var deadline time.Time
	if err := pool.QueryRow(ctx, `update clip set upload_cleanup_at = now() - interval '1 minute'
		where id = $1 returning upload_cleanup_at`, pending).Scan(&deadline); err != nil {
		t.Fatal(err)
	}
	other := deadline.Add(time.Second)
	opts := DeleteOptions{ExpectedStatus: clips.StatusPending, ExpectedUploadCleanupAt: &other, OwnershipStopped: true}
	if ok, _ := s.DeleteClipRowAndAssets(ctx, pending, opts); ok || !exists(pending) {
		t.Fatal("deleted with a moved deadline")
	}
	future := time.Now().Add(time.Hour)
	if _, err := pool.Exec(ctx, `update clip set upload_cleanup_at = $2 where id = $1`, pending, future); err != nil {
		t.Fatal(err)
	}
	opts.ExpectedUploadCleanupAt = &future
	if ok, _ := s.DeleteClipRowAndAssets(ctx, pending, opts); ok || !exists(pending) {
		t.Fatal("deleted before the deadline was due")
	}
	if _, err := pool.Exec(ctx, `update clip set upload_cleanup_at = $2 where id = $1`, pending, deadline); err != nil {
		t.Fatal(err)
	}
	opts.ExpectedUploadCleanupAt = &deadline
	if ok, err := s.DeleteClipRowAndAssets(ctx, pending, opts); err != nil || !ok || exists(pending) {
		t.Fatalf("due cleanup not deleted: ok=%v err=%v", ok, err)
	}
	// OwnershipStopped skips the gates.
	if len(media.stopped) != 1 || media.stopped[0] != ready {
		t.Fatalf("media stopped for %v", media.stopped)
	}

	// A missing clip is not an error.
	if ok, err := s.DeleteClipRowAndAssets(ctx, ready, DeleteOptions{}); err != nil || !ok {
		t.Fatalf("delete: ok=%v err=%v", ok, err)
	}
	if ok, err := s.DeleteClipRowAndAssets(ctx, ready, DeleteOptions{}); err != nil || ok {
		t.Fatalf("second delete: ok=%v err=%v", ok, err)
	}
}

func clipExists(t *testing.T, pool *pgxpool.Pool, id string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(context.Background(), `select exists (select 1 from clip where id = $1)`, id).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestUploadTicketRequiresClip(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	var id string
	if err := pool.QueryRow(ctx, `insert into clip (author_id,title) values ($1,'upload') returning id`, user.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	const insert = `insert into upload_ticket (owner_id,target_id,storage_key,content_type,expected_bytes,expires_at)
 values ($1,$2,'uploads/file.mp4','video/mp4',1,now())`
	if _, err := pool.Exec(ctx, insert, user.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "delete from clip where id=$1", id); err != nil {
		t.Fatal(err)
	}
	if ticket, err := SelectVideoTicket(ctx, pool, id, user.ID); err != nil || ticket != nil {
		t.Fatalf("ticket after clip deletion: %v, %v", ticket, err)
	}
	if _, err := pool.Exec(ctx, insert, user.ID, id); db.ErrorCode(err) != "23503" {
		t.Fatalf("expected foreign key violation, got %v", err)
	}
}
