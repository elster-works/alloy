package uploadsapi

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestUploadClipPart(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	data := []byte("0123456789")
	id := createOK(t, c, videoBody(int64(len(data))))

	check := checkOperation(t, "uploadClipPart")

	check(putPart(f.Client, id, 1, data), http.StatusUnauthorized, "unauthorized")
	// Someone else's clip answers as if it did not exist.
	check(putPart(bob, id, 1, data), http.StatusNotFound, "not_found")
	check(putPart(c, "00000000-0000-4000-8000-000000000000", 1, data), http.StatusNotFound, "not_found")
	check(putPart(c, id, 2, data), http.StatusBadRequest, "bad_request")
	check(c.Do("PUT", "/api/v1/clips/"+id+"/upload/parts/x", data), http.StatusBadRequest, "validation_failed")
	check(putPart(c, id, 0, data), http.StatusBadRequest, "validation_failed")
	check(putPart(c, "not-a-uuid", 1, data), http.StatusBadRequest, "validation_failed")
	check(putPart(c, id, 1, data[:4]), http.StatusBadRequest, "bad_request")
	check(putPart(c, id, 1, []byte{}), http.StatusBadRequest, "bad_request")
	// Too long: refused by the declared length, and by the bounded copy
	// when the length is not declared.
	check(putPart(c, id, 1, append(data, 'x')), http.StatusRequestEntityTooLarge, "payload_too_large")
	check(putPart(c, id, 1, chunked(append(data, 'x'))), http.StatusRequestEntityTooLarge, "payload_too_large")
	check(putPart(c, id, 1, chunked(data[:3])), http.StatusBadRequest, "bad_request")

	// A failed part is retried on the same ticket; the last whole copy wins.
	check(putPart(c, id, 1, []byte("XXXXXXXXXX")), http.StatusNoContent, "")
	check(putPart(c, id, 1, chunked(data)), http.StatusNoContent, "")
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, http.StatusNoContent), "completeClipUpload")
	key := f.ticket(id).StorageKey
	path, err := f.storage.Clips.Path(key)
	testutil.NoError(t, err)
	if got, _ := os.ReadFile(path); !bytes.Equal(got, data) {
		t.Fatalf("joined = %q", got)
	}

	// A used ticket takes no more bytes.
	check(putPart(c, id, 1, data), http.StatusGone, "gone")

	// Nor does an expired one.
	expired := createOK(t, c, videoBody(4))
	f.Exec(`update upload_ticket set expires_at = now() - interval '1 second' where target_id = $1`, expired)
	check(putPart(c, expired, 1, []byte("abcd")), http.StatusGone, "gone")
}

func TestCompleteClipUpload(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})

	check := func(res *testutil.Response, status int, message string) {
		t.Helper()
		spectest.Check(t, res.Expect(t, status), "completeClipUpload")
		if message != "" && !strings.Contains(string(res.Body), message) {
			t.Fatalf("body = %s, want %q", res.Body, message)
		}
	}
	complete := func(client *testutil.Client, id string) *testutil.Response {
		return client.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil)
	}

	id := createOK(t, c, videoBody(5))
	check(complete(f.Client, id), http.StatusUnauthorized, "")
	check(complete(bob, id), http.StatusNotFound, "")
	// No parts yet: the parts stay retryable.
	check(complete(c, id), http.StatusBadRequest, "Upload could not be completed")
	putPart(c, id, 1, []byte("hello")).Expect(t, http.StatusNoContent)

	deadline := func() time.Time {
		return testutil.Value[time.Time](t, f.Pool, `select upload_cleanup_at from clip where id = $1`, id)
	}
	before := deadline()
	check(complete(c, id), http.StatusNoContent, "")
	ticket := f.ticket(id)
	if ticket.UsedAt == nil {
		t.Fatal("ticket not used")
	}
	after := deadline()
	ttl := time.Duration(f.cfg.Limits().UploadTTLSec) * time.Second
	if !after.Equal(ticket.UsedAt.Add(ttl)) || after.Before(before) {
		t.Fatalf("deadline %v, used %v", after, ticket.UsedAt)
	}

	// Completing twice is idempotent, even after the ticket expired.
	f.Exec(`update upload_ticket set expires_at = now() - interval '1 hour' where target_id = $1`, id)
	check(complete(c, id), http.StatusNoContent, "")

	if !deadline().Equal(after) {
		t.Fatal("idempotent completion extended an already used ticket")
	}

	// Exact bytes in place with the ticket still unused (a crash between
	// storage and the database): completion finishes the handoff.
	crashed := createOK(t, c, videoBody(3))
	if _, err := f.storage.Clips.Put(f.ticket(crashed).StorageKey, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	check(complete(c, crashed), http.StatusNoContent, "")
	if f.ticket(crashed).UsedAt == nil {
		t.Fatal("recovered ticket not used")
	}

	// Bytes of the wrong size at the destination.
	wrong := createOK(t, c, videoBody(3))
	if _, err := f.storage.Clips.Put(f.ticket(wrong).StorageKey, strings.NewReader("abcd")); err != nil {
		t.Fatal(err)
	}
	check(complete(c, wrong), http.StatusBadRequest, "unexpected bytes")

	// An expired ticket with nothing joined.
	late := createOK(t, c, videoBody(3))
	putPart(c, late, 1, []byte("abc")).Expect(t, http.StatusNoContent)
	f.Exec(`update upload_ticket set expires_at = now() - interval '1 second' where target_id = $1`, late)
	check(complete(c, late), http.StatusGone, "")
}

func TestCancelClipUpload(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	cancel := func(client *testutil.Client, id string) *testutil.Response {
		return client.Do("DELETE", "/api/v1/clips/"+id+"/upload", nil)
	}

	data := bytes.Repeat([]byte{7}, 1000)
	id := createOK(t, c, videoBody(int64(len(data))))
	putPart(c, id, 1, data).Expect(t, http.StatusNoContent)
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), "uploads/"+id); len(files) != 1 {
		t.Fatalf("staged files = %v", files)
	}
	spectest.Check(t, cancel(f.Client, id).Expect(t, http.StatusUnauthorized), "cancelClipUpload")
	spectest.Check(t, cancel(bob, id).Expect(t, http.StatusNotFound), "cancelClipUpload")
	spectest.Check(t, cancel(c, id).Expect(t, http.StatusNoContent), "cancelClipUpload")
	if f.ticket(id) != nil {
		t.Fatal("ticket survives")
	}
	if f.clipStatus(id) != "pending" {
		t.Fatalf("clip status = %s", f.clipStatus(id))
	}
	// The aborted upload leaves no file once its deletion runs.
	f.waitDeletions()
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), "uploads"); len(files) != 0 {
		t.Fatalf("files left: %v", files)
	}
	spectest.Check(t, cancel(c, id).Expect(t, http.StatusNotFound), "cancelClipUpload")

	// A used ticket is no longer open.
	done := uploadSmall(t, c, []byte("abc"))
	spectest.Check(t, cancel(c, done).Expect(t, http.StatusGone), "cancelClipUpload")
}

func TestGetClipUploadStatusAndIdempotentCreate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})

	body := videoBody(1000)
	body["clientClipId"] = "11111111-1111-4111-8111-111111111111"
	first := spectest.Check(t, create(t, c, body).Expect(t, http.StatusCreated), "createClip")
	var created1, created2 struct {
		ClipID string `json:"clipId"`
	}
	first.JSON(t, &created1)

	// Retrying with the same clientClipId, fileSize and contentType returns the
	// existing pending clip and open upload ticket instead of duplicating.
	second := spectest.Check(t, create(t, c, body).Expect(t, http.StatusOK), "createClip")
	second.JSON(t, &created2)
	if created2.ClipID != created1.ClipID {
		t.Fatalf("idempotent retry created %q, want %q", created2.ClipID, created1.ClipID)
	}

	putPart(c, created1.ClipID, 1, bytes.Repeat([]byte{9}, 1000)).Expect(t, http.StatusNoContent)

	res := spectest.Check(t, c.Get("/api/v1/clips/"+created1.ClipID+"/upload").Expect(t, http.StatusOK), "getClipUploadStatus")
	var status struct {
		ClipID        string `json:"clipId"`
		UploadedParts []int  `json:"uploadedParts"`
		PartCount     int    `json:"partCount"`
	}
	res.JSON(t, &status)
	if status.ClipID != created1.ClipID || len(status.UploadedParts) != 1 || status.UploadedParts[0] != 1 {
		t.Fatalf("upload status = %+v", status)
	}

	spectest.Check(t, f.Client.Get("/api/v1/clips/"+created1.ClipID+"/upload").Expect(t, http.StatusUnauthorized), "getClipUploadStatus")
	spectest.Check(t, bob.Get("/api/v1/clips/"+created1.ClipID+"/upload").Expect(t, http.StatusNotFound), "getClipUploadStatus")

	c.Do("POST", "/api/v1/clips/"+created1.ClipID+"/upload/complete", nil).Expect(t, http.StatusNoContent)
	spectest.Check(t, c.Get("/api/v1/clips/"+created1.ClipID+"/upload").Expect(t, http.StatusGone), "getClipUploadStatus")
}
