package clipsapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func trimBody(start, end any) map[string]any { return map[string]any{"startMs": start, "endMs": end} }

func TestTrimClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})

	t.Run("accepted", func(t *testing.T) {
		id := f.clip(clipSeed{Author: owner.ID})
		autoThumb := storage.ClipAssetDir(id) + "/thumb-auto.jpg"
		f.Exec(`update clip set thumb_key = $2, thumb_blur_hash = 'x' where id = $1`, id, autoThumb)
		renditionKey := f.rendition(id, "720p60", true)
		sub := f.hub.Subscribe(owner.ID)
		defer sub.Close()

		res := ownerClient.Do("POST", clipPath(id, "/trim"), spectest.Request(t, "trimClip", trimBody(1000, 2000)))
		spectest.Check(t, res.Expect(t, 200), "trimClip")
		got := testutil.ReadJSON[clips.Clip](t, res)
		if got.Status != clips.StatusProcessing || got.TrimStartMs == nil || *got.TrimStartMs != 1000 ||
			*got.TrimEndMs != 2000 || len(got.Renditions) != 0 || got.ThumbKey != nil || !got.EncodeActive {
			t.Fatalf("trimmed clip = %+v", got)
		}
		f.media.CheckQueued(t, f.Pool, id, false)
		for _, key := range []string{renditionKey, autoThumb} {
			if n := f.Count(`select count(*) from storage_deletion where storage_key = $1`, key); n != 1 {
				t.Fatalf("%s not queued for deletion", key)
			}
		}
		if ns := testutil.Value[string](t, f.Pool, `select namespace from storage_deletion where storage_key = $1`, autoThumb); ns != "thumbnails" {
			t.Fatalf("thumb queued in %s", ns)
		}
		if e, ok := nextEvent(t, sub).(clips.QueueUpsert); !ok || e.Clip.ID != id {
			t.Fatalf("event = %#v", e)
		}
	})

	t.Run("picked poster", func(t *testing.T) {
		inside := f.clip(clipSeed{Author: owner.ID, ThumbKey: new("p/inside.jpg"), ThumbTimeMs: new(int32(2000))})
		outside := f.clip(clipSeed{Author: owner.ID, ThumbKey: new("p/outside.jpg"), ThumbTimeMs: new(int32(9000))})
		var got clips.Clip
		ownerClient.Do("POST", clipPath(inside, "/trim"), trimBody(1000, 5000)).Expect(t, 200).JSON(t, &got)
		if got.ThumbKey == nil {
			t.Fatal("poster inside the cut was dropped")
		}
		ownerClient.Do("POST", clipPath(outside, "/trim"), trimBody(1000, 5000)).Expect(t, 200).JSON(t, &got)
		if got.ThumbKey != nil {
			t.Fatal("poster outside the cut was kept")
		}
	})

	t.Run("full range clears a trim", func(t *testing.T) {
		id := f.clip(clipSeed{Author: owner.ID, TrimStartMs: new(int32(1000)), TrimEndMs: new(int32(5000)), CutKey: new("cut.mp4")})
		var got clips.Clip
		ownerClient.Do("POST", clipPath(id, "/trim"), trimBody(0, 30000)).Expect(t, 200).JSON(t, &got)
		if got.TrimStartMs != nil || got.TrimEndMs != nil || got.Status != clips.StatusProcessing {
			t.Fatalf("cleared clip = %+v", got)
		}
	})

	ready := f.clip(clipSeed{Author: owner.ID})
	for name, body := range map[string]any{
		"too short":      trimBody(1000, 1999),
		"fraction":       trimBody(1000.5, 5000),
		"negative":       trimBody(-1, 5000),
		"zero end":       trimBody(0, 0),
		"missing end":    map[string]any{"startMs": 0},
		"missing start":  map[string]any{"endMs": 5000},
		"unsafe integer": trimBody(0, 1<<54),
		"string":         trimBody("0", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			spectest.CheckError(t, ownerClient.Do("POST", clipPath(ready, "/trim"), body), "trimClip", 400, "validation_failed")
		})
	}

	image := f.clip(clipSeed{Author: owner.ID, MediaKind: clips.MediaImage})
	noSource := f.clip(clipSeed{Author: owner.ID, NoSource: true})
	noDuration := f.clip(clipSeed{Author: owner.ID, DurationMs: new(int32(0))})
	untrimmed := f.clip(clipSeed{Author: owner.ID})
	trimmed := f.clip(clipSeed{Author: owner.ID, TrimStartMs: new(int32(1000)), TrimEndMs: new(int32(5000)), CutKey: new("cut.mp4")})
	for _, tc := range []struct {
		name, id, message string
		body              map[string]any
	}{
		{"image", image, "This operation requires a video", trimBody(0, 2000)},
		{"no source", noSource, "Clip has no source media", trimBody(0, 2000)},
		{"no duration", noDuration, "Clip duration is unknown", trimBody(0, 2000)},
		{"clamped too short", untrimmed, "The trimmed range is too short", trimBody(29500, 31000)},
		{"whole clip", untrimmed, "The trim covers the whole clip", trimBody(20, 29990)},
		{"unchanged", trimmed, "The trim is unchanged", trimBody(1000, 5000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := ownerClient.Do("POST", clipPath(tc.id, "/trim"), tc.body)
			spectest.CheckError(t, res, "trimClip", 400, "bad_request")
			if !strings.Contains(string(res.Body), tc.message) {
				t.Fatalf("body %s, want %q", res.Body, tc.message)
			}
		})
	}

	spectest.CheckError(t, adminClient.Do("POST", clipPath(ready, "/trim"), trimBody(0, 2000)), "trimClip", 403, "forbidden")
	processing := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusProcessing})
	spectest.CheckError(t, ownerClient.Do("POST", clipPath(processing, "/trim"), trimBody(0, 2000)), "trimClip", 409, "clip_state_conflict")
	running := f.clip(clipSeed{Author: owner.ID, EncodeRun: true})
	spectest.CheckError(t, ownerClient.Do("POST", clipPath(running, "/trim"), trimBody(0, 2000)), "trimClip", 409, "clip_busy")
	spectest.CheckError(t, ownerClient.Do("POST", clipPath(missingID, "/trim"), trimBody(0, 2000)), "trimClip", 404, "not_found")
	spectest.CheckError(t, ownerClient.Do("POST", clipPath("x", "/trim"), trimBody(0, 2000)), "trimClip", 400, "validation_failed")
	spectest.CheckError(t, f.NewBrowser().Do("POST", clipPath(ready, "/trim"), trimBody(0, 2000)), "trimClip", 401, "unauthorized")
}

// TestReEncodeSupersededClip retries a failed clip after the same recording
// was uploaded again and took over its dedup key.
func TestReEncodeSupersededClip(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	owner, client := f.NewUser(testutil.UserOptions{})
	const claimKey = `update clip set upload_dedup_key = 'rec-1', upload_dedup_content_type = 'video/mp4', upload_dedup_size_bytes = 10 where id = $1`
	reEncode := func(id string) *testutil.Response { return client.Do("POST", clipPath(id, "/re-encode"), nil) }
	seed := func(status string) string { return f.clip(clipSeed{Author: owner.ID, Status: status}) }

	failed, replacement := seed(clips.StatusFailed), seed(clips.StatusReady)
	f.Exec(claimKey, failed)
	f.Exec(claimKey, replacement)
	spectest.CheckError(t, reEncode(failed), "reEncodeClip", 409, "clip_superseded")
	if got := testutil.Value[string](t, f.Pool, `select status || (encode_request_id is null) from clip where id = $1`, failed); got != "failedtrue" {
		t.Fatalf("refused clip = %s", got)
	}

	// The replacement may also claim the key while the retry runs.
	f.Exec(`update clip set status = 'failed' where id = $1`, replacement)
	racing := seed(clips.StatusProcessing)
	tx, err := f.Pool.Begin(ctx)
	testutil.NoError(t, err)
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	_, err = tx.Exec(ctx, claimKey, racing)
	testutil.NoError(t, err)
	result := make(chan *testutil.Response, 1)
	go func() { result <- reEncode(failed) }()
	testutil.Eventually(t, 10*time.Second, "the retry to wait for the key", func() (bool, string) {
		return testutil.Value[bool](t, f.Pool, `select exists (select from pg_stat_activity
			where datname = current_database() and wait_event_type = 'Lock')`), ""
	})
	testutil.NoError(t, tx.Commit(ctx))
	spectest.CheckError(t, <-result, "reEncodeClip", 409, "clip_superseded")

	// With the newer clip out of the way, the failed one can run again.
	f.Exec(`update clip set status = 'failed' where id = $1`, racing)
	spectest.Check(t, reEncode(failed).Expect(t, 200), "reEncodeClip")
}

func TestReEncodeClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	_, otherClient := f.NewUser(testutil.UserOptions{})

	reEncode := func(client *testutil.Client, id string) *testutil.Response {
		return client.Do("POST", clipPath(id, "/re-encode"), nil)
	}

	// Failed clip with a committed source: back to processing, forced run.
	failed := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusFailed, FailureReason: new("boom")})
	f.Exec(`update clip set encode_stage = 'encoding', encode_progress = 40 where id = $1`, failed)
	sub := f.hub.Subscribe(owner.ID)
	defer sub.Close()
	res := spectest.Check(t, reEncode(ownerClient, failed).Expect(t, 200), "reEncodeClip")
	got := testutil.ReadJSON[clips.Clip](t, res)
	if got.Status != clips.StatusProcessing || got.FailureReason != nil || got.EncodeStage != nil || got.EncodeProgress != 0 {
		t.Fatalf("re-encoded failed clip = %+v", got)
	}
	f.media.CheckQueued(t, f.Pool, failed, true)
	if e, ok := nextEvent(t, sub).(clips.QueueUpsert); !ok || e.Clip.ID != failed {
		t.Fatalf("event = %#v", e)
	}

	// Failed clip whose only media is the staged upload a failed run kept.
	staged := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusFailed, NoSource: true})
	f.Exec(`insert into upload_ticket (owner_id, target_id, storage_key, content_type, expected_bytes, expires_at)
		values ($1, $2, 'up/x.mp4', 'video/mp4', 10, now())`, owner.ID, staged)
	spectest.Check(t, reEncode(adminClient, staged).Expect(t, 200), "reEncodeClip")

	gone := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusFailed, NoSource: true})
	spectest.CheckError(t, reEncode(ownerClient, gone), "reEncodeClip", 409, "clip_source_missing")
	failedRunning := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusFailed, EncodeRun: true})
	spectest.CheckError(t, reEncode(ownerClient, failedRunning), "reEncodeClip", 409, "clip_busy")

	// Ready clips: a clean one is admin only, a recovering one the author's.
	clean := f.clip(clipSeed{Author: owner.ID})
	spectest.CheckError(t, reEncode(ownerClient, clean), "reEncodeClip", 403, "forbidden")
	res = spectest.Check(t, reEncode(adminClient, clean).Expect(t, 200), "reEncodeClip")
	res.JSON(t, &got)
	if got.Status != clips.StatusReady || !got.EncodeActive {
		t.Fatalf("re-encoded ready clip = %+v", got)
	}
	// Its request is now queued, so another one is refused.
	spectest.CheckError(t, reEncode(adminClient, clean), "reEncodeClip", 409, "clip_busy")
	recovering := f.clip(clipSeed{Author: owner.ID, FailureReason: new("ladder failed")})
	spectest.Check(t, reEncode(ownerClient, recovering).Expect(t, 200), "reEncodeClip")

	pending := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusPending, NoSource: true})
	spectest.CheckError(t, reEncode(ownerClient, pending), "reEncodeClip", 409, "clip_state_conflict")
	spectest.CheckError(t, reEncode(otherClient, failed), "reEncodeClip", 403, "forbidden")
	spectest.CheckError(t, f.NewBrowser().Do("POST", clipPath(failed, "/re-encode"), nil), "reEncodeClip", 401, "unauthorized")
}

func TestReEncodeClipLimits(t *testing.T) {
	f := newFixture(t)
	_, client := f.NewUser(testutil.UserOptions{})
	spectest.CheckError(t, client.Do("POST", clipPath("x", "/re-encode"), nil), "reEncodeClip", 400, "validation_failed")
	spectest.CheckError(t, client.Do("POST", clipPath(missingID, "/re-encode"), nil), "reEncodeClip", 404, "not_found")
	for range 8 {
		client.Do("POST", clipPath(missingID, "/re-encode"), nil).Expect(t, 404)
	}
	spectest.CheckError(t, client.Do("POST", clipPath(missingID, "/re-encode"), nil), "reEncodeClip", 429, "rate_limited")
}

func viewCount(f *fixture, id string) int {
	return f.Count(`select view_count from clip where id = $1`, id)
}

func TestRecordClipView(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, otherClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	disabled, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})

	id := f.clip(clipSeed{Author: owner.ID})
	anon := f.NewBrowser()
	res := spectest.Check(t, anon.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204), "recordClipView")
	cookie := res.Cookie("funkbild_viewer")
	if cookie == nil || !httpx.IsUUID(cookie.Value) || cookie.Value[14] != '4' ||
		!strings.ContainsRune("89ab", rune(cookie.Value[19])) || cookie.Value != strings.ToLower(cookie.Value) ||
		cookie.MaxAge != 31536000 || cookie.Path != "/" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure {
		t.Fatalf("viewer cookie = %+v", cookie)
	}
	if viewCount(f, id) != 1 {
		t.Fatal("anonymous view not counted")
	}
	// The cookie jar sends the id back: counted once, no new cookie.
	res = anon.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	if rows := f.Count(`select count(*) from clip_view where clip_id = $1`, id); rows != 1 {
		t.Fatalf("repeat view left %d rows", rows)
	}
	if res.Cookie("funkbild_viewer") != nil || viewCount(f, id) != 1 {
		t.Fatalf("repeat view: cookie %v count %d", res.Cookie("funkbild_viewer"), viewCount(f, id))
	}
	if key := testutil.Value[string](t, f.Pool, `select viewer_key from clip_view where clip_id = $1`, id); key != "anon:"+cookie.Value {
		t.Errorf("anonymous viewer key %q", key)
	}
	for _, bad := range []string{"0B5C1A52-8F6E-4D3C-9A1B-2C3D4E5F6A7B", "nope", cookie.Value + "0"} {
		res = f.NewBrowser(&http.Cookie{Name: "funkbild_viewer", Value: bad, Path: "/"}).
			Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
		if c := res.Cookie("funkbild_viewer"); c == nil || c.Value == bad || c.Value == cookie.Value || !httpx.IsUUID(c.Value) {
			t.Fatalf("malformed cookie %q: replacement %v", bad, c)
		}
	}

	// Signed-in viewers count once per user, without a cookie.
	res = otherClient.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	otherClient.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	if res.Cookie("funkbild_viewer") != nil || viewCount(f, id) != 5 {
		t.Fatalf("signed-in view: cookie %v count %d", res.Cookie("funkbild_viewer"), viewCount(f, id))
	}

	disabledClient.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	if key := testutil.Value[string](t, f.Pool, `select viewer_key from clip_view where clip_id = $1 and user_id = $2`, id, disabled.ID); key != "user:"+disabled.ID {
		t.Errorf("disabled viewer key %q", key)
	}

	private := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPrivate})
	processing := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusProcessing})
	byDisabled := f.clip(clipSeed{Author: disabled.ID})
	unlisted := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyUnlisted})
	for _, tc := range []struct {
		name   string
		client *testutil.Client
		id     string
		want   int
	}{
		{"unlisted anonymous", f.NewBrowser(), unlisted, 204},
		{"private anonymous", f.NewBrowser(), private, 404},
		{"private other user", otherClient, private, 404},
		{"private owner", ownerClient, private, 204},
		{"private admin", adminClient, private, 204},
		{"processing owner", ownerClient, processing, 404},
		{"processing admin", adminClient, processing, 404},
		{"disabled author anonymous", f.NewBrowser(), byDisabled, 404},
		{"disabled author as owner", disabledClient, byDisabled, 404},
		{"disabled author admin", adminClient, byDisabled, 204},
		{"missing", f.NewBrowser(), missingID, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := spectest.Check(t, tc.client.Do("POST", clipPath(tc.id, "/views"), nil), "recordClipView")
			res.Expect(t, tc.want)
			if tc.want == 404 && res.Cookie("funkbild_viewer") != nil {
				t.Fatal("cookie set on an error")
			}
		})
	}
	spectest.CheckError(t, f.NewBrowser().Do("POST", clipPath("x", "/views"), nil), "recordClipView", 400, "validation_failed")

	// One statement for an anonymous view; the session lookup adds one.
	known := f.NewBrowser()
	known.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	if n := f.statements(func() { known.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204) }); n != 1 {
		t.Errorf("anonymous view ran %d statements, want 1", n)
	}
	if n := f.statements(func() { ownerClient.Do("POST", clipPath(unlisted, "/views"), nil).Expect(t, 204) }); n != 2 {
		t.Errorf("signed-in view ran %d statements, want 2", n)
	}
}

func TestRecordClipViewRateLimit(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	id := f.clip(clipSeed{Author: owner.ID})
	anon := f.NewBrowser()
	// Errors count too: the limit runs before the access check.
	anon.Do("POST", clipPath(missingID, "/views"), nil).Expect(t, 404)
	for range 59 {
		anon.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
	}
	res := anon.Do("POST", clipPath(id, "/views"), nil)
	spectest.CheckError(t, res, "recordClipView", 429, "rate_limited")
	if res.Cookie("funkbild_viewer") != nil {
		t.Fatal("cookie set on 429")
	}
	// Signed-in viewers are not limited.
	ownerClient.Do("POST", clipPath(id, "/views"), nil).Expect(t, 204)
}
