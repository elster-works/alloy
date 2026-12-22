package uploadsapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type clipJSON struct {
	Status          string  `json:"status"`
	SourceSizeBytes *int64  `json:"sourceSizeBytes"`
	ThumbVersion    *string `json:"thumbVersion"`
	ThumbBlurHash   *string `json:"thumbBlurHash"`
	SourceVersion   *string `json:"sourceVersion"`
	SourceType      *string `json:"sourceContentType"`
	Width           *int32  `json:"width"`
	Height          *int32  `json:"height"`
}

func finalize(c *testutil.Client, id string) *testutil.Response {
	return c.Do("POST", "/api/v1/clips/"+id+"/finalize", nil)
}

func TestFinalizeClip(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})

	checkReply := checkOperation(t, "finalizeClip")
	check := func(res *testutil.Response, status int, code, message string) {
		t.Helper()
		checkReply(res, status, code)
		if message != "" && !strings.Contains(string(res.Body), message) {
			t.Fatalf("body = %s, want %q", res.Body, message)
		}
	}
	failedWith := func(id, reason string) {
		t.Helper()
		var status string
		var failure *string
		testutil.NoError(t, f.Pool.QueryRow(context.Background(), `select status, failure_reason from clip where id = $1`, id).Scan(&status, &failure))
		if status != "failed" || failure == nil || *failure != reason {
			t.Fatalf("clip %s: %s %v, want failed %q", id, status, failure, reason)
		}
		if f.ticket(id) != nil {
			t.Fatalf("clip %s keeps its ticket", id)
		}
	}

	id := uploadSmall(t, c, []byte("video"))
	check(finalize(f.Client, id), http.StatusUnauthorized, "", "")
	check(finalize(bob, id), http.StatusForbidden, "forbidden", "")
	// The author only; admins get 403 too.
	check(finalize(admin, id), http.StatusForbidden, "forbidden", "")
	check(finalize(c, "00000000-0000-4000-8000-000000000000"), http.StatusNotFound, "", "")

	res := check2(t, finalize(c, id), http.StatusOK)
	clip := testutil.ReadJSON[clipJSON](t, res)
	if clip.Status != "processing" || clip.SourceSizeBytes == nil || *clip.SourceSizeBytes != 5 {
		t.Fatalf("clip = %+v", clip)
	}
	f.media.CheckQueued(t, f.Pool, id, false)
	cleanup := testutil.Value[*time.Time](t, f.Pool, `select upload_cleanup_at from clip where id = $1`, id)
	if cleanup != nil {
		t.Fatal("deadline survives finalize")
	}
	check(finalize(c, id), http.StatusConflict, "clip_state_conflict", "Clip is already processing")

	// Cancelled ticket.
	cancelled := createOK(t, c, videoBody(3))
	c.Do("DELETE", "/api/v1/clips/"+cancelled+"/upload", nil).Expect(t, http.StatusNoContent)
	check(finalize(c, cancelled), http.StatusBadRequest, "bad_request", "Upload ticket missing")
	failedWith(cancelled, "Upload ticket missing")

	// Never completed.
	missing := createOK(t, c, videoBody(3))
	check(finalize(c, missing), http.StatusBadRequest, "bad_request", "Upload bytes are missing")
	failedWith(missing, "Upload bytes are missing")

	// Recover a completed upload even if both deadlines passed after the
	// storage write and before the ticket could be marked used.
	stage := func(bytes string) string {
		t.Helper()
		id := createOK(t, c, videoBody(3))
		_, err := f.storage.Clips.Put(f.ticket(id).StorageKey, strings.NewReader(bytes))
		testutil.NoError(t, err)
		return id
	}
	expire := func(id string) {
		f.Exec(`update upload_ticket set expires_at = now() - interval '1 minute' where target_id = $1`, id)
	}
	crashed := stage("abc")
	expire(crashed)
	f.Exec(`update clip set upload_cleanup_at = now() - interval '1 second' where id = $1`, crashed)
	check2(t, finalize(c, crashed), http.StatusOK)
	if f.clipStatus(crashed) != "processing" {
		t.Fatal("recovered clip not processing")
	}

	// An incomplete upload needs a live ticket. After completion only the
	// extended deadline counts. Neither a missing nor a past one grants more time.
	short := stage("ab")
	expire(short)
	late := uploadSmall(t, c, []byte("abc"))
	f.Exec(`update clip set upload_cleanup_at = now() - interval '1 second' where id = $1`, late)
	noDeadline := uploadSmall(t, c, []byte("abc"))
	f.Exec(`update clip set upload_cleanup_at = null where id = $1`, noDeadline)
	for _, id := range []string{short, late, noDeadline} {
		check(finalize(c, id), http.StatusGone, "gone", "Upload ticket expired")
		failedWith(id, "Upload ticket expired")
	}
	short = stage("ab")
	check(finalize(c, short), http.StatusBadRequest, "bad_request", "Upload size did not match declared size")

	// A quota lowered during the upload.
	over := uploadSmall(t, c, []byte("abcdef"))
	f.setQuota(alice.ID, 3)
	check(finalize(c, over), http.StatusRequestEntityTooLarge, "storage_quota_exceeded", "")
	failedWith(over, "Storage quota exceeded")
	f.Exec(`update "user" set storage_quota_mode = 'inherit', storage_quota_bytes = null where id = $1`, alice.ID)
	// So does the instance default, for an account that inherits it.
	inherited := uploadSmall(t, c, []byte("abcdef"))
	_, err := f.cfg.ReplaceLimits(context.Background(), config.LimitsRequest{
		DefaultStorageQuotaBytes: httpx.Optional[int64]{Set: true, Value: 3},
	})
	testutil.NoError(t, err)
	check(finalize(c, inherited), http.StatusRequestEntityTooLarge, "storage_quota_exceeded", "")
	failedWith(inherited, "Storage quota exceeded")
	_, err = f.cfg.ReplaceLimits(context.Background(), config.LimitsRequest{})
	testutil.NoError(t, err)

	// After recovery, the staged object must also match the clip.
	resized := stage("abc")
	f.Exec(`update clip set source_size_bytes = 4 where id = $1`, resized)
	check(finalize(c, resized), http.StatusBadRequest, "bad_request", "")
	failedWith(resized, "Upload size did not match declared size")

	// Staged type differs from the clip's declared type.
	retyped := stage("abc")
	f.Exec(`update clip set source_content_type = 'image/png' where id = $1`, retyped)
	check(finalize(c, retyped), http.StatusBadRequest, "bad_request", "")
	failedWith(retyped, "Upload content type did not match declared type")

	// None of it, the repeat included, may cancel an encode.
	if _, stopped := f.media.Snapshot(); len(stopped) != 0 {
		t.Fatalf("finalize stopped media work on %v", stopped)
	}
}

func check2(t *testing.T, res *testutil.Response, status int) *testutil.Response {
	t.Helper()
	return spectest.Check(t, res.Expect(t, status), "finalizeClip")
}

func TestFailClipUpload(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})
	fail := func(client *testutil.Client, id string) *testutil.Response {
		return client.Do("POST", "/api/v1/clips/"+id+"/fail", nil)
	}

	data := []byte("abcdef")
	id := createOK(t, c, videoBody(int64(len(data))))
	putPart(c, id, 1, data).Expect(t, http.StatusNoContent)
	spectest.Check(t, fail(f.Client, id).Expect(t, http.StatusUnauthorized), "failClipUpload")
	spectest.Check(t, fail(bob, id).Expect(t, http.StatusForbidden), "failClipUpload")
	spectest.Check(t, fail(admin, id).Expect(t, http.StatusForbidden), "failClipUpload")
	spectest.Check(t, fail(c, "00000000-0000-4000-8000-000000000000").Expect(t, http.StatusNotFound), "failClipUpload")
	if _, stopped := f.media.Snapshot(); len(stopped) != 0 {
		t.Fatalf("refused requests stopped media work on %v", stopped)
	}
	spectest.Check(t, fail(c, id).Expect(t, http.StatusNoContent), "failClipUpload")
	var status, reason string
	var progress int
	testutil.NoError(t, f.Pool.QueryRow(context.Background(), `select status, failure_reason, encode_progress from clip where id = $1`, id).Scan(&status, &reason, &progress))
	if status != "failed" || reason != "Upload failed" || progress != 0 || f.ticket(id) != nil {
		t.Fatalf("clip = %s %q %d", status, reason, progress)
	}
	// The reservation is released.
	f.setQuota(alice.ID, int64(len(data)))
	createOK(t, c, videoBody(int64(len(data))))
	f.waitDeletions()
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), "uploads/"+id); len(files) != 0 {
		t.Fatalf("staged files left: %v", files)
	}

	res := fail(c, id)
	spectest.Check(t, res.Expect(t, http.StatusConflict), "failClipUpload")
	if res.ErrorCode() != "clip_state_conflict" {
		t.Fatalf("code = %s", res.ErrorCode())
	}

	// A processing clip can be failed too.
	f.Exec(`update "user" set storage_quota_mode = 'inherit', storage_quota_bytes = null where id = $1`, alice.ID)
	processing := uploadSmall(t, c, []byte("xyz"))
	finalize(c, processing).Expect(t, http.StatusOK)
	spectest.Check(t, fail(c, processing).Expect(t, http.StatusNoContent), "failClipUpload")
	if f.clipStatus(processing) != "failed" {
		t.Fatal("processing clip not failed")
	}

	// A ready clip may still be encoding its ladder; refusing the call must
	// leave that alone.
	_, before := f.media.Snapshot()
	ready := f.readyClip(alice.ID, "video", "v", "video/mp4", new(int32(1000)))
	if res := fail(c, ready); res.ErrorCode() != "clip_state_conflict" {
		t.Fatalf("failing a ready clip: %d %s", res.StatusCode, res.Body)
	}
	if _, stopped := f.media.Snapshot(); len(stopped) != len(before) {
		t.Fatalf("refused request stopped media work on %v", stopped)
	}
}

func TestExpiryWorker(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})

	// An abandoned upload with a staged part.
	abandoned := createOK(t, c, videoBody(10))
	putPart(c, abandoned, 1, []byte("0123456789")).Expect(t, http.StatusNoContent)
	// A completed object whose ticket never got marked used (a crash
	// between storage and the database): the worker adopts it.
	adopted := createOK(t, c, videoBody(3))
	if _, err := f.storage.Clips.Put(f.ticket(adopted).StorageKey, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	// One that is not due yet.
	alive := createOK(t, c, videoBody(3))

	f.Exec(`update clip set upload_cleanup_at = now() - interval '1 second' where id = any($1::uuid[])`, []string{abandoned, adopted})
	f.uploads.Start()
	f.uploads.WakeExpiry()

	testutil.Eventually(t, 15*time.Second, "expired uploads to be cleaned", func() (bool, string) {
		if status := f.clipStatus(abandoned); status != "" {
			return false, "abandoned clip still " + status
		}
		ticket := f.ticket(adopted)
		return ticket != nil && ticket.UsedAt != nil, "adopted ticket not marked used"
	})
	cleanup := testutil.Value[time.Time](t, f.Pool, `select upload_cleanup_at from clip where id = $1`, adopted)
	if !cleanup.After(time.Now()) || f.clipStatus(adopted) != "pending" {
		t.Fatalf("adopted clip: %s deadline %v", f.clipStatus(adopted), cleanup)
	}
	if f.clipStatus(alive) != "pending" || f.ticket(alive) == nil {
		t.Fatal("a live upload was cleaned")
	}
	if f.ticket(abandoned) != nil {
		t.Fatal("abandoned ticket survives")
	}
	f.waitDeletions()
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), "uploads/"+abandoned); len(files) != 0 {
		t.Fatalf("abandoned files left: %v", files)
	}
	// The adopted clip finalizes normally.
	spectest.Check(t, finalize(c, adopted).Expect(t, http.StatusOK), "finalizeClip")
}
