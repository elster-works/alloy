package storage

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/work"
)

func newTestStorage(t *testing.T) (*Storage, *pgxpool.Pool) {
	t.Helper()
	pool := testutil.DB(t)
	e := testutil.Env(t, "postgres://unused/db", nil)
	s, err := New(e.Storage, pool, logx.Discard())
	testutil.NoError(t, err)
	return s, pool
}

type ledgerRow struct {
	abortUpload bool
	reason      string
	sourceType  string
	sourceID    *string
	nextAttempt time.Time
	attempts    int
	revision    int
	lastError   *string
}

func readLedger(t *testing.T, pool *pgxpool.Pool, namespace Namespace, key string) (ledgerRow, bool) {
	t.Helper()
	var row ledgerRow
	err := pool.QueryRow(context.Background(),
		`select abort_upload, reason, source_type, source_id, next_attempt_at, attempts, revision, last_error
		 from storage_deletion where namespace = $1 and storage_key = $2`,
		string(namespace), key,
	).Scan(&row.abortUpload, &row.reason, &row.sourceType, &row.sourceID, &row.nextAttempt,
		&row.attempts, &row.revision, &row.lastError)
	if db.IsNoRows(err) {
		return row, false
	}
	testutil.NoError(t, err)
	return row, true
}

func ledgerCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	return testutil.Value[int](t, pool, `select count(*) from storage_deletion`)
}

func TestEnqueueInsideTransaction(t *testing.T) {
	t.Parallel()
	_, pool := newTestStorage(t)
	ctx := context.Background()
	input := DeletionInput{Namespace: NamespaceClips, Key: "aa/bb/x/source.mp4", Reason: "clip deleted", Source: DeletionSource{Type: "clip"}}

	rollback := errors.New("rollback")
	err := db.Tx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := EnqueueDeletion(ctx, tx, input); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if _, ok := readLedger(t, pool, NamespaceClips, input.Key); ok {
		t.Fatal("rolled-back intent persisted")
	}

	err = db.Tx(ctx, pool, func(tx pgx.Tx) error {
		_, err := EnqueueDeletion(ctx, tx, input)
		return err
	})
	testutil.NoError(t, err)
	row, ok := readLedger(t, pool, NamespaceClips, input.Key)
	if !ok || row.reason != "clip deleted" || row.sourceID != nil || row.revision != 1 || row.attempts != 0 {
		t.Fatalf("committed intent = %+v, %v", row, ok)
	}
}

func TestEnqueueMergesIntents(t *testing.T) {
	t.Parallel()
	_, pool := newTestStorage(t)
	ctx := context.Background()
	key := "uploads/r/a/source.mp4"
	later := time.Now().Add(time.Hour).Truncate(time.Microsecond)

	if _, err := EnqueueDeletion(ctx, pool, StagedUploadDeletionIntent(key, "upload cancelled", DeletionSource{Type: "upload-ticket", ID: "t1"})); err != nil {
		t.Fatal(err)
	}
	first, _ := readLedger(t, pool, NamespaceClips, key)

	// A second producer: weaker abort, later deadline. The abort stays, the
	// earlier deadline stays, the labels are the newest.
	_, err := EnqueueDeletion(ctx, pool, DeletionInput{
		Namespace: NamespaceClips, Key: key, Reason: "  expired  ",
		Source: DeletionSource{Type: "upload-expiry"}, RunAt: later,
	})
	testutil.NoError(t, err)
	row, _ := readLedger(t, pool, NamespaceClips, key)
	if !row.abortUpload || row.reason != "expired" || row.sourceType != "upload-expiry" || row.sourceID != nil ||
		!row.nextAttempt.Equal(first.nextAttempt) || row.revision != 2 {
		t.Fatalf("merged = %+v (first %+v)", row, first)
	}

	// Duplicates within one batch merge the same way.
	err = EnqueueDeletions(ctx, pool, []DeletionInput{
		{Namespace: NamespaceAssets, Key: "k.webp", AbortUpload: true, Reason: "one", Source: DeletionSource{Type: "a"}, RunAt: later},
		{Namespace: NamespaceAssets, Key: "k.webp", Reason: "two", Source: DeletionSource{Type: "b"}, RunAt: later.Add(time.Hour)},
		{Namespace: NamespaceThumbnails, Key: "k.webp", Reason: "three", Source: DeletionSource{Type: "c"}},
	})
	testutil.NoError(t, err)
	row, _ = readLedger(t, pool, NamespaceAssets, "k.webp")
	if !row.abortUpload || row.reason != "two" || row.sourceType != "b" || !row.nextAttempt.Equal(later) {
		t.Fatalf("batch merge = %+v", row)
	}
	if _, ok := readLedger(t, pool, NamespaceThumbnails, "k.webp"); !ok {
		t.Fatal("other namespace not enqueued")
	}
}

func TestEnqueueValidation(t *testing.T) {
	t.Parallel()
	_, pool := newTestStorage(t)
	ctx := context.Background()
	valid := DeletionInput{Namespace: NamespaceClips, Key: "a/b", Reason: "r", Source: DeletionSource{Type: "t"}}
	for name, mutate := range map[string]func(*DeletionInput){
		"namespace": func(in *DeletionInput) { in.Namespace = "other" },
		"key":       func(in *DeletionInput) { in.Key = "a/../b" },
		"reason":    func(in *DeletionInput) { in.Reason = "   " },
		"long":      func(in *DeletionInput) { in.Reason = strings.Repeat("x", 501) },
		"type":      func(in *DeletionInput) { in.Source.Type = "" },
		"id":        func(in *DeletionInput) { in.Source.ID = " " },
	} {
		input := valid
		mutate(&input)
		if _, err := EnqueueDeletion(ctx, pool, input); !errors.Is(err, ErrInvalidDeletion) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := ledgerCount(t, pool); n != 0 {
		t.Fatalf("%d rows after invalid input", n)
	}
}

func TestAdoptWritesCancelsReservations(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	writes := []ObjectRef{{NamespaceAssets, "01/23/x/avatar-1.webp"}, {NamespaceThumbnails, "01/23/x/thumb-1.jpg"}}
	before := time.Now()
	testutil.NoError(t, s.ReserveWrites(ctx, writes, "attempt-1"))
	row, ok := readLedger(t, pool, NamespaceAssets, writes[0].Key)
	if !ok || row.sourceType != SourcePrewrite || *row.sourceID != "attempt-1" || row.reason != "pending upload" ||
		row.nextAttempt.Before(before.Add(reservationDelay-time.Millisecond)) {
		t.Fatalf("reservation = %+v", row)
	}
	err := db.Tx(ctx, pool, func(tx pgx.Tx) error { return AdoptWrites(ctx, tx, writes[:1]) })
	testutil.NoError(t, err)
	if _, ok := readLedger(t, pool, NamespaceAssets, writes[0].Key); ok {
		t.Fatal("adopted reservation remains")
	}
	if _, ok := readLedger(t, pool, NamespaceThumbnails, writes[1].Key); !ok {
		t.Fatal("unrelated reservation cancelled")
	}
}

// ---- Deletion runs ----

func insertClip(t *testing.T, pool *pgxpool.Pool, authorID string, columns map[string]any) string {
	t.Helper()
	names, placeholders, args := []string{"author_id", "title"}, []string{"$1", "$2"}, []any{authorID, "clip"}
	for name, value := range columns {
		args = append(args, value)
		names = append(names, name)
		placeholders = append(placeholders, "$"+strconv.Itoa(len(args)))
	}
	var id string
	err := pool.QueryRow(context.Background(),
		`insert into clip (`+strings.Join(names, ", ")+`) values (`+strings.Join(placeholders, ", ")+`) returning id`,
		args...).Scan(&id)
	testutil.NoError(t, err)
	return id
}

func runOnce(t *testing.T, s *Storage) work.RunResult {
	t.Helper()
	result, err := s.Deletions.runOne(context.Background())
	testutil.NoError(t, err)
	return result
}

func putObject(t *testing.T, store *Store, key string) {
	t.Helper()
	if _, err := store.Put(key, strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, store *Store, key string) bool {
	t.Helper()
	ok, err := store.Exists(key)
	testutil.NoError(t, err)
	return ok
}

func TestDeletionRemovesUnreferencedObject(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	thumb := ClipAssetDir(testClipID) + "/thumb-1.jpg"
	putObject(t, s.Thumbnails, thumb)
	for _, key := range ThumbnailVariantKeys(thumb) {
		putObject(t, s.Thumbnails, key)
	}
	upload := "uploads/r/a/source.mp4"
	if _, err := s.Clips.WriteUploadPart(upload, 1, 4, 8, strings.NewReader("aaaa")); err != nil {
		t.Fatal(err)
	}
	err := EnqueueDeletions(ctx, pool, []DeletionInput{
		{Namespace: NamespaceThumbnails, Key: thumb, Reason: "clip deleted", Source: DeletionSource{Type: "clip"}},
		StagedUploadDeletionIntent(upload, "upload cancelled", DeletionSource{Type: "upload-ticket"}),
	})
	testutil.NoError(t, err)

	if r := runOnce(t, s); !r.Worked {
		t.Fatalf("first run = %+v", r)
	}
	if r := runOnce(t, s); !r.Worked {
		t.Fatalf("second run = %+v", r)
	}
	if r := runOnce(t, s); r.Worked || !r.NextRunAt.IsZero() {
		t.Fatalf("empty ledger run = %+v", r)
	}
	if exists(t, s.Thumbnails, thumb) {
		t.Fatal("thumbnail survives")
	}
	for _, key := range ThumbnailVariantKeys(thumb) {
		if exists(t, s.Thumbnails, key) {
			t.Fatalf("variant %s survives", key)
		}
	}
	full, _ := s.Clips.Path(upload)
	if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("upload parts survive: %v", err)
	}
	if n := ledgerCount(t, pool); n != 0 {
		t.Fatalf("%d ledger rows remain", n)
	}
}

func TestDeletionSkipsReferencedObject(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	key := "01/23/" + testClipID + "/source.mp4"
	putObject(t, s.Clips, key)
	if _, err := EnqueueDeletion(ctx, pool, DeletionInput{Namespace: NamespaceClips, Key: key, Reason: "r", Source: DeletionSource{Type: "t"}}); err != nil {
		t.Fatal(err)
	}
	// Shutdown between selecting and deleting must leave the object and
	// its original deadline intact for the next worker.
	pending, found, err := s.Deletions.selectNext(ctx)
	if err != nil || !found {
		t.Fatalf("select deletion: found=%v err=%v", found, err)
	}
	// A failed reference check must never authorize deleting the object.
	tx, err := pool.Begin(ctx)
	testutil.NoError(t, err)
	testutil.NoError(t, tx.Rollback(ctx))
	if done, err := s.runDeletion(ctx, tx, pending); done || !errors.Is(err, pgx.ErrTxClosed) || !exists(t, s.Clips, key) {
		t.Fatalf("deletion after failed lookup: done=%v err=%v", done, err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	result, err := s.Deletions.process(stopped, pending)
	testutil.NoError(t, err)
	unchanged, ok := readLedger(t, pool, NamespaceClips, key)
	if result.Worked || !result.NextRunAt.Equal(pending.nextAttempt) || !ok ||
		unchanged.attempts != 0 || !unchanged.nextAttempt.Equal(pending.nextAttempt) || !exists(t, s.Clips, key) {
		t.Fatalf("interrupted deletion: result=%+v ledger=%+v", result, unchanged)
	}
	// The key is referenced again (in another case) after the intent.
	insertClip(t, pool, user.ID, map[string]any{"source_key": strings.ToUpper(key)})

	before := time.Now()
	if r := runOnce(t, s); !r.Worked {
		t.Fatalf("run = %+v", r)
	}
	if !exists(t, s.Clips, key) {
		t.Fatal("referenced object deleted")
	}
	row, ok := readLedger(t, pool, NamespaceClips, key)
	if !ok || row.attempts != 0 || row.nextAttempt.Before(before.Add(LiveReferenceRecheck-time.Second)) ||
		row.nextAttempt.After(time.Now().Add(LiveReferenceRecheck)) {
		t.Fatalf("deferred row = %+v", row)
	}
	// Not due yet: the worker reports when it will be.
	if r := runOnce(t, s); r.Worked || !r.NextRunAt.Equal(row.nextAttempt) {
		t.Fatalf("early run = %+v, want next %v", r, row.nextAttempt)
	}
}

func TestDeletionWaitsForMediaRun(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	runID := "9a9a9a9a-0000-4000-8000-000000000001"
	clipID := insertClip(t, pool, user.ID, map[string]any{"encode_run_id": runID})
	key := ClipAssetDir(clipID) + "/720p.mp4"
	thumb := ClipAssetDir(clipID) + "/thumb-2.jpg"
	putObject(t, s.Clips, key)
	putObject(t, s.Thumbnails, thumb)

	for _, tc := range []struct {
		namespace Namespace
		key       string
		source    DeletionSource
		want      reference
	}{
		{NamespaceClips, key, DeletionSource{Type: "clip"}, referenceRun},
		{NamespaceClips, key, DeletionSource{Type: SourceMediaRun}, referenceRun},
		{NamespaceClips, key, DeletionSource{Type: SourceMediaRun, ID: runID}, referenceNone},
		{NamespaceThumbnails, thumb + ".w320.webp", DeletionSource{Type: "poster-request"}, referenceRun},
		{NamespaceThumbnails, thumb, DeletionSource{Type: SourceMediaRun, ID: runID}, referenceNone},
		{NamespaceClips, "uploads/r/a/source.mp4", DeletionSource{Type: "clip"}, referenceNone},
	} {
		got, err := checkReference(ctx, pool, tc.namespace, tc.key, tc.source)
		if err != nil || got != tc.want {
			t.Errorf("checkReference(%s, %s, %+v) = %v, %v; want %v", tc.namespace, tc.key, tc.source, got, err, tc.want)
		}
	}

	// A reservation waits for the run too, rather than being adopted.
	if _, err := EnqueueDeletion(ctx, pool, PrewriteDeletionIntent(NamespaceClips, key, "att", "")); err != nil {
		t.Fatal(err)
	}
	runOnce(t, s)
	if _, ok := readLedger(t, pool, NamespaceClips, key); !ok || !exists(t, s.Clips, key) {
		t.Fatal("reservation under an active run was settled")
	}
}

func TestPrewriteReservation(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	key, _ := VersionedAssetKey(user.ID, AssetAvatar, "aaaabbbbccccdddd1111222233334444")
	putObject(t, s.Assets, key)
	if _, err := EnqueueDeletion(ctx, pool, PrewriteAssetDeletionIntent(key, "att", "")); err != nil {
		t.Fatal(err)
	}

	// While the write is fenced the reservation is deferred, whatever the
	// database says.
	end := s.beginWrite(NamespaceAssets, strings.ToUpper(key))
	if !s.WriteActive(NamespaceAssets, key) {
		t.Error("fence not visible")
	}
	runOnce(t, s)
	end()
	if s.WriteActive(NamespaceAssets, key) {
		t.Fatal("fence outlives the write")
	}
	if _, ok := readLedger(t, pool, NamespaceAssets, key); !ok || !exists(t, s.Assets, key) {
		t.Fatal("fenced reservation settled")
	}

	// A row now points at the object: the reservation is adopted, the
	// object kept.
	testutil.Exec(t, pool, `update "user" set image = $2 where id = $1`, user.ID, UserAssetURL(key, time.Now()))
	testutil.Exec(t, pool, `update storage_deletion set next_attempt_at = now()`)
	if r := runOnce(t, s); !r.Worked {
		t.Fatalf("run = %+v", r)
	}
	if _, ok := readLedger(t, pool, NamespaceAssets, key); ok {
		t.Fatal("adopted reservation remains")
	}
	if !exists(t, s.Assets, key) {
		t.Fatal("adopted object deleted")
	}

	// An ordinary deletion of the same key is referenced and deferred.
	if _, err := EnqueueDeletion(ctx, pool, DeletionInput{Namespace: NamespaceAssets, Key: key, Reason: "x", Source: DeletionSource{Type: "user-asset"}}); err != nil {
		t.Fatal(err)
	}
	runOnce(t, s)
	if row, ok := readLedger(t, pool, NamespaceAssets, key); !ok || row.nextAttempt.Before(time.Now().Add(time.Minute)) {
		t.Fatalf("referenced asset row = %+v, %v", row, ok)
	}
}

func TestDeletionBackoffAfterFailure(t *testing.T) {
	t.Parallel()
	s, pool := newTestStorage(t)
	ctx := context.Background()
	key := "aa/bb/x/stuck.mp4"
	// A non-empty directory where the object should be makes the delete
	// fail every time.
	putObject(t, s.Clips, key+"/inner")
	if _, err := EnqueueDeletion(ctx, pool, DeletionInput{Namespace: NamespaceClips, Key: key, Reason: "r", Source: DeletionSource{Type: "t"}}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ previous, seconds int }{
		{0, 5}, {1, 10}, {2, 20}, {5, 160}, {9, 2560}, {10, 3600}, {50, 3600},
	} {
		testutil.Exec(t, pool, `update storage_deletion set attempts = $1, next_attempt_at = now() - interval '1 second'`, tc.previous)
		attempt := tc.previous + 1
		before := time.Now()
		if r := runOnce(t, s); !r.Worked {
			t.Fatalf("attempt %d: run = %+v", attempt, r)
		}
		row, ok := readLedger(t, pool, NamespaceClips, key)
		if !ok || row.attempts != attempt || row.lastError == nil || *row.lastError == "" {
			t.Fatalf("attempt %d: row = %+v", attempt, row)
		}
		wantDelay := time.Duration(tc.seconds) * time.Second
		if row.nextAttempt.Before(before.Add(wantDelay-time.Millisecond)) || row.nextAttempt.After(time.Now().Add(wantDelay)) {
			t.Fatalf("attempt %d: next attempt %v not %v after %v", attempt, row.nextAttempt, wantDelay, before)
		}
	}
	testutil.Exec(t, pool, `update storage_deletion set next_attempt_at = now() - interval '1 second'`)

	// An error Postgres cannot store as it is must not stall the ledger.
	row, _, err := s.Deletions.selectNext(ctx)
	testutil.NoError(t, err)
	recorded, err := s.Deletions.recordFailure(ctx, row, "unlink \x00\xff"+strings.Repeat("ü", 600), time.Now())
	if err != nil || !recorded {
		t.Fatalf("binary failure recorded = %v, %v", recorded, err)
	}
	if stored, _ := readLedger(t, pool, NamespaceClips, key); *stored.lastError != "unlink \uFFFD"+strings.Repeat("ü", lastErrorLimit-8) {
		t.Fatalf("stored failure %q", *stored.lastError)
	}

	// A failure recorded against a revision a producer has since replaced
	// is dropped: the new intent owns the row.
	if _, err := EnqueueDeletion(ctx, pool, DeletionInput{Namespace: NamespaceClips, Key: key, Reason: "again", Source: DeletionSource{Type: "t"}}); err != nil {
		t.Fatal(err)
	}
	recorded, err = s.Deletions.recordFailure(ctx, row, "stale", time.Now())
	if err != nil || recorded {
		t.Fatalf("stale failure recorded = %v, %v", recorded, err)
	}
}
