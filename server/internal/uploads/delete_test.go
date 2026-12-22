package uploads

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// stopMedia is a MediaQueue that only records which clips it stopped.
type stopMedia struct {
	mu      sync.Mutex
	stopped []string
}

func (m *stopMedia) Wake() {}

func (m *stopMedia) WithClipMediaStopped(_ context.Context, clipID string, fn func() error) error {
	m.mu.Lock()
	m.stopped = append(m.stopped, clipID)
	m.mu.Unlock()
	return fn()
}

func TestDeleteClipRowAndAssets(t *testing.T) {
	pool := testutil.DB(t)
	log := logx.Discard()
	st, err := storage.New(testutil.Env(t, pool.Config().ConnString(), nil).Storage, pool, log)
	testutil.NoError(t, err)
	media := &stopMedia{}
	s := New(Options{Pool: pool, Storage: st, Hub: clips.NewHub(pool, log), Media: media, Logger: log})
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	deadline := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	future := deadline.Add(time.Hour)
	moved := deadline.Add(time.Microsecond)
	for _, tc := range []struct {
		name, status string
		current      *time.Time
		selected     time.Time
		wantDeleted  bool
	}{
		{"already ready", clips.StatusReady, &deadline, deadline, false},
		{"no deadline", clips.StatusPending, nil, deadline, false},
		{"deadline moved", clips.StatusPending, &moved, deadline, false},
		{"still live", clips.StatusPending, &future, future, false},
		{"expired", clips.StatusPending, &deadline, deadline, true},
	} {
		id := testutil.Value[string](t, pool, `
			insert into clip (author_id, title, status, upload_cleanup_at)
			values ($1, 'c', $2, $3) returning id`, author.ID, tc.status, tc.current)
		deleted, err := s.deleteClipRow(ctx, id, &tc.selected)
		gone := !testutil.Value[bool](t, pool, `select exists (select from clip where id = $1)`, id)
		if err != nil || deleted != tc.wantDeleted || gone != tc.wantDeleted {
			t.Fatalf("%s: deleted=%v gone=%v err=%v", tc.name, deleted, gone, err)
		}
	}
	if len(media.stopped) != 0 {
		t.Fatal("scheduled deletion tried to acquire the gates twice")
	}

	id := testutil.Value[string](t, pool, `insert into clip (author_id, title, status) values ($1, 'c', 'ready') returning id`, author.ID)
	for _, want := range []bool{true, false} {
		ok, err := s.DeleteClipRowAndAssets(ctx, id)
		if err != nil || ok != want {
			t.Fatalf("delete: ok=%v want=%v err=%v", ok, want, err)
		}
	}
	if len(media.stopped) != 2 || media.stopped[0] != id || media.stopped[1] != id {
		t.Fatalf("media stopped for %v", media.stopped)
	}
}

func TestUploadTicketRequiresClip(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	id := testutil.Value[string](t, pool, `insert into clip (author_id,title) values ($1,'upload') returning id`, user.ID)
	const insert = `insert into upload_ticket (owner_id,target_id,storage_key,content_type,expected_bytes,expires_at)
 values ($1,$2,'uploads/file.mp4','video/mp4',1,now())`
	testutil.Exec(t, pool, insert, user.ID, id)
	testutil.Exec(t, pool, "delete from clip where id=$1", id)
	if ticket, err := SelectVideoTicket(ctx, pool, id, user.ID); err != nil || ticket != nil {
		t.Fatalf("ticket after clip deletion: %v, %v", ticket, err)
	}
	if _, err := pool.Exec(ctx, insert, user.ID, id); db.ErrorCode(err) != "23503" {
		t.Fatalf("expected foreign key violation, got %v", err)
	}
}
