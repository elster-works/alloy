package clipops_test

import (
	"context"
	"testing"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clipops"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// TestRecordViewMatchesEvaluate keeps the view statement's inline policy in
// step with clips.Evaluate under PolicyEngagement.
func TestRecordViewMatchesEvaluate(t *testing.T) {
	pool := testutil.DB(t)
	ops := &clipops.Service{Pool: pool}
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabledAuthor := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	admin := testutil.CreateUser(t, pool, testutil.UserOptions{Role: "admin"})
	disabledAdmin := testutil.CreateUser(t, pool, testutil.UserOptions{Role: "admin", Status: "disabled"})
	stranger := testutil.CreateUser(t, pool, testutil.UserOptions{})

	viewers := map[string]*auth.User{
		"anonymous": nil, "author": &author, "disabled author": &disabledAuthor,
		"admin": &admin, "disabled admin": &disabledAdmin, "stranger": &stranger,
	}
	for _, owner := range []auth.User{author, disabledAuthor} {
		for _, status := range []string{clips.StatusPending, clips.StatusProcessing, clips.StatusReady, clips.StatusFailed} {
			for _, privacy := range []string{clips.PrivacyPublic, clips.PrivacyUnlisted, clips.PrivacyPrivate} {
				id := testutil.Value[string](t, pool, `
					insert into clip (author_id, title, status, privacy, source_key, source_content_type)
					values ($1, 'c', $2, $3, 'x/source.mp4', 'video/mp4') returning id`, owner.ID, status, privacy)
				for name, viewer := range viewers {
					_, policyErr := clips.Evaluate(clips.PolicyEngagement, viewer, clips.Subject{
						AuthorID: owner.ID, Privacy: privacy, Status: status, AuthorDisabled: owner.Status == "disabled",
					})
					err := ops.RecordView(ctx, id, clipops.ResolveViewer(viewer, ""))
					if (err == nil) != (policyErr == nil) {
						t.Errorf("owner %s, %s %s, viewer %s: RecordView %v, Evaluate %v",
							owner.Status, status, privacy, name, err, policyErr)
					}
				}
			}
		}
	}
}

// TestViewCountBatch: a new view reaches view_count only with a flush, a
// failed flush keeps its counts for the next one, and a clip deleted before
// the flush is skipped.
func TestViewCountBatch(t *testing.T) {
	pool := testutil.DB(t)
	ops := &clipops.Service{Pool: pool}
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	newClip := func() string {
		return testutil.Value[string](t, pool, `
			insert into clip (author_id, title, status, privacy, source_key, source_content_type)
			values ($1, 'c', 'ready', 'public', 'x/source.mp4', 'video/mp4') returning id`, author.ID)
	}
	count := func(id string) int {
		return testutil.Value[int](t, pool, `select view_count from clip where id = $1`, id)
	}
	view := func(id string, viewer *auth.User) {
		t.Helper()
		testutil.NoError(t, ops.RecordView(ctx, id, clipops.ResolveViewer(viewer, "")))
	}
	kept, deleted := newClip(), newClip()
	viewers := []auth.User{
		testutil.CreateUser(t, pool, testutil.UserOptions{}),
		testutil.CreateUser(t, pool, testutil.UserOptions{}),
	}
	for i := range viewers {
		view(kept, &viewers[i])
		view(kept, &viewers[i])
		view(deleted, &viewers[i])
	}
	view(kept, nil)
	if n := count(kept); n != 0 {
		t.Fatalf("view_count %d before the flush", n)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := ops.FlushViews(canceled); err == nil {
		t.Fatal("flush on a canceled context succeeded")
	}
	testutil.Exec(t, pool, `delete from clip where id = $1`, deleted)
	testutil.NoError(t, ops.FlushViews(ctx))
	if n := count(kept); n != 3 {
		t.Fatalf("view_count %d after the retried flush, want 3", n)
	}
	testutil.NoError(t, ops.FlushViews(ctx))
	if n := count(kept); n != 3 {
		t.Fatalf("view_count %d after an empty flush, want 3", n)
	}
}

// TestViewCountStopsAtMaximum: a clip whose integer counter is full keeps
// its value, and the flush still writes the other clips' views.
func TestViewCountStopsAtMaximum(t *testing.T) {
	pool := testutil.DB(t)
	ops := &clipops.Service{Pool: pool}
	ctx := context.Background()
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	newClip := func(views int) string {
		return testutil.Value[string](t, pool, `
			insert into clip (author_id, title, status, privacy, source_key, source_content_type, view_count)
			values ($1, 'c', 'ready', 'public', 'x/source.mp4', 'video/mp4', $2) returning id`, author.ID, views)
	}
	const maxViews = 1<<31 - 1
	full, almost, fresh := newClip(maxViews), newClip(maxViews-1), newClip(0)
	viewers := []auth.User{
		testutil.CreateUser(t, pool, testutil.UserOptions{}),
		testutil.CreateUser(t, pool, testutil.UserOptions{}),
	}
	for _, id := range []string{full, almost, fresh} {
		for i := range viewers {
			testutil.NoError(t, ops.RecordView(ctx, id, clipops.ResolveViewer(&viewers[i], "")))
		}
	}
	testutil.NoError(t, ops.FlushViews(ctx))
	for id, want := range map[string]int{full: maxViews, almost: maxViews, fresh: 2} {
		if n := testutil.Value[int](t, pool, `select view_count from clip where id = $1`, id); n != want {
			t.Errorf("view_count %d, want %d", n, want)
		}
	}
}

// TestStopViewFlushWritesPending: shutdown writes the counts the timer has
// not flushed yet.
func TestStopViewFlushWritesPending(t *testing.T) {
	pool := testutil.DB(t)
	ops := &clipops.Service{Pool: pool}
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	id := testutil.Value[string](t, pool, `
		insert into clip (author_id, title, status, privacy, source_key, source_content_type)
		values ($1, 'c', 'ready', 'public', 'x/source.mp4', 'video/mp4') returning id`, author.ID)
	ops.StartViewFlush(logx.Discard())
	testutil.NoError(t, ops.RecordView(t.Context(), id, clipops.ResolveViewer(nil, "")))
	ops.StopViewFlush(logx.Discard())
	if n := testutil.Value[int](t, pool, `select view_count from clip where id = $1`, id); n != 1 {
		t.Fatalf("view_count %d after shutdown, want 1", n)
	}
}
