package uploadsapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func discard(c *testutil.Client, id string) *testutil.Response {
	return c.Do("POST", "/api/v1/clips/"+id+"/discard", nil)
}

func TestDiscardClipUpload(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})
	check := checkOperation(t, "discardClipUpload")

	// An upload with a staged part. Only its author may drop it.
	data := []byte("abcdef")
	id := createOK(t, c, videoBody(int64(len(data))))
	putPart(c, id, 1, data).Expect(t, http.StatusNoContent)
	check(discard(f.Client, id), http.StatusUnauthorized, "unauthorized")
	check(discard(bob, id), http.StatusForbidden, "forbidden")
	check(discard(admin, id), http.StatusForbidden, "forbidden")
	check(discard(c, id), http.StatusNoContent, "")
	if status := f.clipStatus(id); status != "" || f.ticket(id) != nil {
		t.Fatalf("discarded clip is still %s", status)
	}
	check(discard(c, id), http.StatusNotFound, "not_found")
	// The reservation is released and the staged bytes go.
	f.setQuota(alice.ID, int64(len(data)))
	next := createOK(t, c, videoBody(int64(len(data))))
	f.waitDeletions()
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), "uploads/"+id); len(files) != 0 {
		t.Fatalf("staged files left: %v", files)
	}

	// A cancelled ticket leaves a pending clip that can still be discarded.
	c.Do("DELETE", "/api/v1/clips/"+next+"/upload", nil).Expect(t, http.StatusNoContent)
	check(discard(c, next), http.StatusNoContent, "")
	f.Exec(`update "user" set storage_quota_mode = 'inherit', storage_quota_bytes = null where id = $1`, alice.ID)

	// Completed bytes that were never finalized are still an upload.
	joined := uploadSmall(t, c, data)
	check(discard(c, joined), http.StatusNoContent, "")

	// Past finalize nothing is removed, and a running encode is left alone.
	saved := uploadSmall(t, c, data)
	finalize(c, saved).Expect(t, http.StatusOK)
	_, stopped := f.media.Snapshot()
	for _, status := range []string{"processing", "ready", "failed"} {
		f.Exec(`update clip set status = $2 where id = $1`, saved, status)
		check(discard(c, saved), http.StatusConflict, "clip_state_conflict")
		if got := f.clipStatus(saved); got != status {
			t.Fatalf("clip is %q after a refused discard, want %q", got, status)
		}
	}
	if _, after := f.media.Snapshot(); len(after) != len(stopped) {
		t.Fatal("a refused discard interrupted media work")
	}
}

// A trim puts a saved clip back into processing, which is what an upload
// looks like after finalize. Cancelling must not reach it.
func TestDiscardKeepsTrimmedClip(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	id := f.readyClip(alice.ID, "video", "clips/saved/source.mp4", "video/mp4", new(int32(60_000)))
	f.Exec(`update clip set status = 'processing', trim_start_ms = 0, trim_end_ms = 5000 where id = $1`, id)

	checkOperation(t, "discardClipUpload")(discard(c, id), http.StatusConflict, "clip_state_conflict")
	if key := testutil.Value[string](t, f.Pool, `select source_key from clip where id = $1`, id); key != "clips/saved/source.mp4" {
		t.Fatalf("source key = %q", key)
	}
	if n := f.Count(`select count(*) from storage_deletion`); n != 0 {
		t.Fatalf("%d deletions queued for a refused discard", n)
	}
}

// Exactly one of a finalize and a discard that arrive together wins, and the
// loser changes nothing.
func TestDiscardRacesFinalize(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	won := map[string]int{}
	for round := range 20 {
		id := uploadSmall(t, c, []byte("abc"))
		// Give each side a head start in turn, so both orders come up.
		replies := testutil.ConcurrentRequests(t, 2, func(i int) (*testutil.Response, error) {
			if i == round%2 {
				time.Sleep(time.Duration(round) * 100 * time.Microsecond)
			}
			action := "/finalize"
			if i == 1 {
				action = "/discard"
			}
			return c.Request("POST", "/api/v1/clips/"+id+action, nil)
		})
		finalized, discarded := replies[0], replies[1]
		switch status := f.clipStatus(id); status {
		case "processing":
			won["finalize"]++
			if finalized.StatusCode != http.StatusOK || discarded.StatusCode != http.StatusConflict ||
				discarded.ErrorCode() != "clip_state_conflict" {
				t.Fatalf("finalize won with %d, discard answered %d %s", finalized.StatusCode, discarded.StatusCode, discarded.Body)
			}
			if f.ticket(id) == nil {
				t.Fatal("the refused discard removed the staged upload")
			}
		case "":
			won["discard"]++
			if discarded.StatusCode != http.StatusNoContent || finalized.StatusCode != http.StatusNotFound {
				t.Fatalf("discard won with %d, finalize answered %d %s", discarded.StatusCode, finalized.StatusCode, finalized.Body)
			}
		default:
			t.Fatalf("clip is %q after the race: finalize %d %s, discard %d %s", status,
				finalized.StatusCode, finalized.Body, discarded.StatusCode, discarded.Body)
		}
	}
	t.Logf("winners: %v", won)
}

// Native clients cancel with the scope they upload with.
func TestDiscardWithDraftToken(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, _ := f.NewUser(testutil.UserOptions{})
	token := auth.RandomToken(32)
	f.Exec(`insert into auth_session (token_hash, user_id, expires_at, client_kind, permissions, device_name)
		values ($1, $2, now() + interval '1 day', 'device', ARRAY['clips:upload_draft'], 'Rune')`,
		auth.HashToken(token), alice.ID)
	device := *f.Client
	device.Header = http.Header{"Authorization": {"Bearer " + token}}
	id := createOK(t, &device, createBody{"contentType": "video/mp4", "sizeBytes": 3, "title": "Draft"})
	checkOperation(t, "discardClipUpload")(discard(&device, id), http.StatusNoContent, "")
	if status := f.clipStatus(id); status != "" {
		t.Fatalf("clip is %q", status)
	}
}

// A clip that failed for good keeps its id. Clients tell this apart from a
// resumable upload by the conflict and start over with a new id and key.
func TestFailedUploadConsumesItsID(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	const id = "22222222-2222-4222-8222-222222222222"
	body := videoBody(6)
	body["clientClipId"], body["dedupKey"] = id, "web:"+id
	if got := createOK(t, c, body); got != id {
		t.Fatalf("clip id = %s", got)
	}
	putPart(c, id, 1, []byte("abcdef")).Expect(t, http.StatusNoContent)
	c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, http.StatusNoContent)
	f.setQuota(alice.ID, 3)
	finalize(c, id).Expect(t, http.StatusRequestEntityTooLarge)
	f.setQuota(alice.ID, 1000)

	checkOperation(t, "createClip")(create(t, c, body), http.StatusConflict, "clip_id_conflict")

	const restarted = "33333333-3333-4333-8333-333333333333"
	body["clientClipId"], body["dedupKey"] = restarted, "web:"+restarted
	if got := createOK(t, c, body); got != restarted {
		t.Fatalf("clip id = %s", got)
	}
	if f.clipStatus(id) != "failed" || f.clipStatus(restarted) != "pending" {
		t.Fatalf("statuses = %s, %s", f.clipStatus(id), f.clipStatus(restarted))
	}
}
