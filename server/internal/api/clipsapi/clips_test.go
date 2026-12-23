package clipsapi_test

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const missingID = "00000000-0000-4000-8000-000000000000"

func clipPath(id string, suffix ...string) string {
	return "/api/v1/clips/" + id + strings.Join(suffix, "")
}

func TestGetClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, otherClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	disabled, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})
	mentioned := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	anon := f.NewBrowser()

	public := f.clip(clipSeed{Author: owner.ID, Title: "public"})
	f.Exec(`insert into clip_mention (clip_id, mentioned_user_id) values ($1, $2)`, public, mentioned.ID)
	unlisted := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyUnlisted})
	private := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPrivate})
	processing := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusProcessing, Unpublished: true})
	byDisabled := f.clip(clipSeed{Author: disabled.ID})

	res := spectest.Check(t, anon.Get(clipPath(public)).Expect(t, http.StatusOK), "getClip")
	body := testutil.ReadJSON[clips.Clip](t, res)
	if body.ID != public || body.Mentions == nil || len(*body.Mentions) != 1 || (*body.Mentions)[0].ID != mentioned.ID {
		t.Fatalf("clip = %+v", body)
	}
	// Uppercase ids are accepted and lowercased.
	anon.Get(clipPath(strings.ToUpper(public))).Expect(t, http.StatusOK)

	cases := []struct {
		name   string
		client *testutil.Client
		id     string
		want   int
	}{
		{"unlisted anonymous", anon, unlisted, 200},
		{"private anonymous", anon, private, 404},
		{"private other user", otherClient, private, 404},
		{"private owner", ownerClient, private, 200},
		{"private admin", adminClient, private, 200},
		{"processing anonymous", anon, processing, 404},
		{"processing other user", otherClient, processing, 404},
		{"processing owner", ownerClient, processing, 200},
		{"processing admin", adminClient, processing, 200},
		{"disabled author anonymous", anon, byDisabled, 404},
		{"disabled author other user", otherClient, byDisabled, 404},
		{"disabled author as owner", disabledClient, byDisabled, 404},
		{"disabled author admin", adminClient, byDisabled, 200},
		{"missing", anon, missingID, 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := spectest.Check(t, tc.client.Get(clipPath(tc.id)), "getClip")
			res.Expect(t, tc.want)
			if tc.want == 404 && res.ErrorCode() != "not_found" {
				t.Fatalf("code %q", res.ErrorCode())
			}
		})
	}
	spectest.CheckError(t, anon.Get(clipPath("not-a-uuid")), "getClip", 400, "validation_failed")

	// One statement anonymous; the session lookup adds one.
	if n := f.statements(func() { anon.Get(clipPath(public)).Expect(t, 200) }); n != 1 {
		t.Errorf("anonymous getClip ran %d statements, want 1", n)
	}
	if n := f.statements(func() { ownerClient.Get(clipPath(public)).Expect(t, 200) }); n != 2 {
		t.Errorf("signed-in getClip ran %d statements, want 2", n)
	}
}

// The three ways to say nothing about a description differ: leaving it out
// keeps the text, null and a blank string clear it.
func TestUpdateClipDescription(t *testing.T) {
	f := newFixture(t)
	owner := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	client := f.SignedIn(owner.ID)
	id := f.clip(clipSeed{Author: owner.ID})
	patch := func(body map[string]any) *string {
		t.Helper()
		res := client.Do("PATCH", clipPath(id), spectest.Request(t, "updateClip", body)).Expect(t, 200)
		clip := testutil.ReadJSON[clips.Clip](t, spectest.Check(t, res, "updateClip"))
		stored := testutil.Value[*string](t, f.Pool, `select description from clip where id = $1`, id)
		if (clip.Description == nil) != (stored == nil) || stored != nil && *stored != *clip.Description {
			t.Fatalf("answered %v, stored %v", clip.Description, stored)
		}
		return stored
	}
	const text = "keep me"
	for name, clear := range map[string]any{"null": nil, "empty": "", "blank": " \n "} {
		patch(map[string]any{"description": text})
		if got := patch(map[string]any{"title": "Renamed"}); got == nil || *got != text {
			t.Errorf("%s: leaving the description out changed it to %v", name, got)
		}
		if got := patch(map[string]any{"description": clear}); got != nil {
			t.Errorf("%s: description is %q, want null", name, *got)
		}
	}
}

func TestUpdateClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, otherClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	disabled, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})
	friend := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	gameID := f.game("Custom Game", "custom-game")

	id := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPrivate, Unpublished: true})
	f.Exec(`insert into clip_tag (clip_id, tag) values ($1, 'old')`, id)
	sub := f.hub.Subscribe(owner.ID)
	defer sub.Close()

	title := strings.Repeat("😀", 98) // 100 code points with the two that are trimmed
	body := map[string]any{
		"title":            "\u0085" + title + "\u3000",
		"description":      "  hello  ",
		"gameId":           strings.ToUpper(gameID),
		"mentionedUserIds": []string{strings.ToUpper(friend.ID), friend.ID, owner.ID, missingID},
		"tags":             []string{"#Ace", "ace", "Clutch!", "#"},
	}
	res := spectest.Check(t, ownerClient.Do("PATCH", clipPath(id), spectest.Request(t, "updateClip", body)).Expect(t, 200), "updateClip")
	got := testutil.ReadJSON[clips.Clip](t, res)
	if got.Title != title || got.Description == nil || *got.Description != "hello" ||
		got.GameID == nil || *got.GameID != gameID || got.Game == nil || *got.Game != "Custom Game" ||
		got.GameRef == nil || strings.Join(got.Tags, ",") != "ace,clutch" ||
		got.Mentions == nil || len(*got.Mentions) != 1 || (*got.Mentions)[0].ID != friend.ID {
		t.Fatalf("updated clip = %+v", got)
	}
	if e, ok := nextEvent(t, sub).(clips.QueueUpsert); !ok || e.Clip.ID != id {
		t.Fatalf("event = %#v", e)
	}

	// A blank string clears the description, null detaches the game, and
	// empty lists clear mentions and tags; other fields stay.
	res = ownerClient.Do("PATCH", clipPath(id), map[string]any{
		"description": "   ", "gameId": nil, "mentionedUserIds": []string{}, "tags": []string{},
	}).Expect(t, 200)
	res.JSON(t, &got)
	if got.Title != title || got.Description != nil || got.GameID != nil || got.Game != nil ||
		len(got.Tags) != 0 || len(*got.Mentions) != 0 {
		t.Fatalf("cleared clip = %+v", got)
	}
	claims, _ := f.hooks.Snapshot()
	if len(claims) != 0 {
		t.Fatalf("claims without a publish: %+v", claims)
	}

	// Making a ready clip public stamps publishedAt once and claims
	// webhook deliveries in the update's transaction.
	f.hooks.SetResult(2)
	res = ownerClient.Do("PATCH", clipPath(id), map[string]any{"privacy": "public"}).Expect(t, 200)
	res.JSON(t, &got)
	if got.Privacy != "public" || got.PublishedAt == nil {
		t.Fatalf("published clip = %+v", got)
	}
	firstStamp := *got.PublishedAt
	claims, woken := f.hooks.Snapshot()
	if len(claims) != 1 || claims[0].ClipID != id || claims[0].DedupKey != "" || !claims[0].InTx ||
		woken[len(woken)-1] != 2 {
		t.Fatalf("claims %+v woken %v", claims, woken)
	}
	// Public again while already public: no new claim, stamp kept.
	adminClient.Do("PATCH", clipPath(id), map[string]any{"privacy": "public"}).Expect(t, 200)
	if claims, _ = f.hooks.Snapshot(); len(claims) != 1 {
		t.Fatalf("claimed while already public: %+v", claims)
	}
	// A round trip through private keeps the first stamp.
	time.Sleep(5 * time.Millisecond)
	ownerClient.Do("PATCH", clipPath(id), map[string]any{"privacy": "private"}).Expect(t, 200)
	res = ownerClient.Do("PATCH", clipPath(id), map[string]any{"privacy": "public"}).Expect(t, 200)
	res.JSON(t, &got)
	if got.PublishedAt == nil || got.PublishedAt.String() != firstStamp.String() {
		t.Fatalf("publishedAt moved from %s to %v", firstStamp, got.PublishedAt)
	}

	// A clip that is not ready is stamped later, by the pipeline.
	processing := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusProcessing, Privacy: clips.PrivacyPrivate, Unpublished: true})
	res = ownerClient.Do("PATCH", clipPath(processing), map[string]any{"privacy": "public"}).Expect(t, 200)
	res.JSON(t, &got)
	if got.PublishedAt != nil {
		t.Fatalf("processing clip stamped: %+v", got)
	}

	// The admin may edit someone else's clip.
	spectest.Check(t, adminClient.Do("PATCH", clipPath(id), map[string]any{"title": "By admin"}).Expect(t, 200), "updateClip")

	for name, body := range map[string]any{
		"blank title":      map[string]any{"title": "   "},
		"long title":       map[string]any{"title": title + "xxx"},
		"null title":       map[string]any{"title": nil},
		"long description": map[string]any{"description": strings.Repeat("x", 2001)},
		"bad game id":      map[string]any{"gameId": "nope"},
		"bad privacy":      map[string]any{"privacy": "friends"},
		"too many tags":    map[string]any{"tags": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}},
		"long tag":         map[string]any{"tags": []string{strings.Repeat("a", 52)}},
		"bad mention":      map[string]any{"mentionedUserIds": []string{"x"}},
		"wrong title type": map[string]any{"title": 5},
		"not an object":    []int{1},
		"null mentions":    map[string]any{"mentionedUserIds": nil},
	} {
		t.Run(name, func(t *testing.T) {
			spectest.CheckError(t, ownerClient.Do("PATCH", clipPath(id), body), "updateClip", 400, "validation_failed")
		})
	}
	spectest.CheckError(t, ownerClient.Do("PATCH", clipPath(id), map[string]any{"gameId": missingID}), "updateClip", 400, "bad_request")
	spectest.CheckError(t, ownerClient.Do("PATCH", clipPath("x"), map[string]any{}), "updateClip", 400, "validation_failed")
	spectest.CheckError(t, f.NewBrowser().Do("PATCH", clipPath(id), map[string]any{}), "updateClip", 401, "unauthorized")
	spectest.CheckError(t, otherClient.Do("PATCH", clipPath(id), map[string]any{"title": "x"}), "updateClip", 403, "forbidden")
	ownClip := f.clip(clipSeed{Author: disabled.ID})
	spectest.CheckError(t, disabledClient.Do("PATCH", clipPath(ownClip), map[string]any{"title": "x"}), "updateClip", 403, "forbidden")
	spectest.CheckError(t, ownerClient.Do("PATCH", clipPath(missingID), map[string]any{"title": "x"}), "updateClip", 404, "not_found")
}

func TestDeleteClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, otherClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})

	id := f.clip(clipSeed{Author: owner.ID})
	dir := strings.TrimSuffix(testutil.Value[string](t, f.Pool, `select source_key from clip where id = $1`, id), "/source.mp4")
	thumbKey := dir + "/thumb-1.jpg"
	f.Exec(`update clip set thumb_key = $2, waveform_key = $3 where id = $1`, id, thumbKey, dir+"/waveform.m4a")
	renditionKey := f.rendition(id, "720p60", true)
	stagedKey := dir + "/upload.mp4"
	f.Exec(`insert into upload_ticket (owner_id, target_id, storage_key, content_type, expected_bytes, expires_at)
		values ($1, $2, $3, 'video/mp4', 10, now() + interval '1 hour')`, owner.ID, id, stagedKey)
	for _, key := range []string{dir + "/source.mp4", dir + "/orphan-run.mp4"} {
		if _, err := f.storage.Clips.Put(key, strings.NewReader("bytes")); err != nil {
			t.Fatal(err)
		}
	}
	// A file Funkbild did not name is not queued.
	testutil.NoError(t, os.WriteFile(filepath.Join(f.storage.Clips.Root(), dir, "hand copied?.mp4"), []byte("x"), 0o644))
	if _, err := f.storage.Thumbnails.Put(thumbKey, strings.NewReader("jpg")); err != nil {
		t.Fatal(err)
	}
	sub := f.hub.Subscribe(owner.ID)
	defer sub.Close()

	spectest.CheckError(t, otherClient.Do("DELETE", clipPath(id), nil), "deleteClip", 403, "forbidden")
	spectest.Check(t, ownerClient.Do("DELETE", clipPath(id), nil).Expect(t, 204), "deleteClip")

	if n := f.Count(`select count(*) from clip where id = $1`, id); n != 0 {
		t.Fatal("clip row survived")
	}
	if n := f.Count(`select count(*) from upload_ticket where target_id = $1`, id); n != 0 {
		t.Fatal("upload ticket survived")
	}
	rows, err := f.Pool.Query(t.Context(), `select namespace, storage_key, abort_upload from storage_deletion`)
	testutil.NoError(t, err)
	queued := map[string]bool{}
	for rows.Next() {
		var ns, key string
		var abort bool
		testutil.NoError(t, rows.Scan(&ns, &key, &abort))
		queued[ns+":"+key] = abort
	}
	want := map[string]bool{
		"clips:" + dir + "/source.mp4":     false,
		"clips:" + dir + "/waveform.m4a":   false,
		"clips:" + dir + "/orphan-run.mp4": false,
		"clips:" + renditionKey:            false,
		"clips:" + stagedKey:               true,
		"thumbnails:" + thumbKey:           false,
	}
	if !maps.Equal(queued, want) {
		t.Fatalf("queued %v, want %v", queued, want)
	}
	if e, ok := nextEvent(t, sub).(clips.QueueRemove); !ok || e.ID != id {
		t.Fatalf("event = %#v", e)
	}
	_, mediaStopped := f.media.Snapshot()
	if len(mediaStopped) != 1 || mediaStopped[0] != id {
		t.Fatalf("media stopped for %v", mediaStopped)
	}

	spectest.CheckError(t, ownerClient.Do("DELETE", clipPath(id), nil), "deleteClip", 404, "not_found")
	other := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusPending, NoSource: true})
	spectest.Check(t, adminClient.Do("DELETE", clipPath(other), nil).Expect(t, 204), "deleteClip")
	spectest.CheckError(t, ownerClient.Do("DELETE", clipPath("x"), nil), "deleteClip", 400, "validation_failed")
	spectest.CheckError(t, f.NewBrowser().Do("DELETE", clipPath(missingID), nil), "deleteClip", 401, "unauthorized")
}

func TestDismissClipFromQueue(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	disabled, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})
	idle := f.clip(clipSeed{Author: owner.ID})
	active := f.clip(clipSeed{Author: owner.ID, Status: clips.StatusProcessing, Unpublished: true})
	sub := f.hub.Subscribe(owner.ID)
	defer sub.Close()

	spectest.Check(t, ownerClient.Do("POST", clipPath(idle, "/queue-dismissal"), nil).Expect(t, 204), "dismissClipFromQueue")
	if e, ok := nextEvent(t, sub).(clips.QueueRemove); !ok || e.ID != idle {
		t.Fatalf("idle dismissal event = %#v", e)
	}
	first := testutil.Value[time.Time](t, f.Pool, `select queue_dismissed_at from clip where id = $1`, idle)
	ownerClient.Do("POST", clipPath(idle, "/queue-dismissal"), nil).Expect(t, 204)
	nextEvent(t, sub)
	if again := testutil.Value[time.Time](t, f.Pool, `select queue_dismissed_at from clip where id = $1`, idle); !again.Equal(first) {
		t.Fatalf("dismissal time moved from %v to %v", first, again)
	}

	ownerClient.Do("POST", clipPath(active, "/queue-dismissal"), nil).Expect(t, 204)
	if e, ok := nextEvent(t, sub).(clips.QueueUpsert); !ok || e.Clip.ID != active {
		t.Fatalf("active dismissal event = %#v", e)
	}

	spectest.CheckError(t, adminClient.Do("POST", clipPath(active, "/queue-dismissal"), nil), "dismissClipFromQueue", 404, "not_found")
	spectest.CheckError(t, ownerClient.Do("POST", clipPath(missingID, "/queue-dismissal"), nil), "dismissClipFromQueue", 404, "not_found")
	spectest.CheckError(t, ownerClient.Do("POST", clipPath("x", "/queue-dismissal"), nil), "dismissClipFromQueue", 400, "validation_failed")
	spectest.CheckError(t, f.NewBrowser().Do("POST", clipPath(idle, "/queue-dismissal"), nil), "dismissClipFromQueue", 401, "unauthorized")
	own := f.clip(clipSeed{Author: disabled.ID})
	spectest.CheckError(t, disabledClient.Do("POST", clipPath(own, "/queue-dismissal"), nil), "dismissClipFromQueue", 403, "forbidden")
}

func TestReannounceClip(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	_, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	id := f.clip(clipSeed{Author: owner.ID})

	f.hooks.SetResult(2)
	spectest.Check(t, adminClient.Do("POST", clipPath(id, "/reannounce"), nil).Expect(t, 204), "reannounceClip")
	claims, woken := f.hooks.Snapshot()
	if len(claims) != 1 || claims[0].ClipID != id || !strings.HasPrefix(claims[0].DedupKey, "clip.reannounce:"+id+":") ||
		len(claims[0].DedupKey) != len("clip.reannounce:"+id+":")+36 || len(woken) != 1 || woken[0] != 2 {
		t.Fatalf("claims %+v woken %v", claims, woken)
	}

	f.hooks.SetResult(0)
	spectest.CheckError(t, adminClient.Do("POST", clipPath(missingID, "/reannounce"), nil), "reannounceClip", 409, "conflict")
	spectest.CheckError(t, adminClient.Do("POST", clipPath("x", "/reannounce"), nil), "reannounceClip", 400, "validation_failed")
	spectest.CheckError(t, ownerClient.Do("POST", clipPath(id, "/reannounce"), nil), "reannounceClip", 403, "forbidden")
	spectest.CheckError(t, f.NewBrowser().Do("POST", clipPath(id, "/reannounce"), nil), "reannounceClip", 401, "unauthorized")
	// Three per minute per user.
	res := adminClient.Do("POST", clipPath(id, "/reannounce"), nil)
	spectest.CheckError(t, res, "reannounceClip", 429, "rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestBatchUpdateAndDeleteClips(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	other, _ := f.NewUser(testutil.UserOptions{})
	c1 := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPublic})
	c2 := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPublic})
	foreign := f.clip(clipSeed{Author: other.ID, Privacy: clips.PrivacyPublic})

	res := spectest.Check(t, ownerClient.Do("POST", "/api/v1/clips/batch-update", map[string]any{
		"clipIds": []string{c1, c2, foreign},
		"privacy": "private",
	}).Expect(t, 200), "batchUpdateClips")
	var upd struct {
		UpdatedIDs []string `json:"updatedIds"`
		Failed     []struct {
			ClipID string `json:"clipId"`
			Code   string `json:"code"`
		} `json:"failed"`
	}
	res.JSON(t, &upd)
	if len(upd.UpdatedIDs) != 2 || len(upd.Failed) != 1 || upd.Failed[0].ClipID != foreign {
		t.Fatalf("batch update result = %+v", upd)
	}
	if got := testutil.Value[string](t, f.Pool, `select privacy from clip where id = $1`, c1); got != clips.PrivacyPrivate {
		t.Fatalf("c1 privacy = %q, want private", got)
	}

	res = spectest.Check(t, ownerClient.Do("POST", "/api/v1/clips/batch-delete", map[string]any{
		"clipIds": []string{c1, foreign, missingID},
	}).Expect(t, 200), "batchDeleteClips")
	var del struct {
		DeletedIDs []string `json:"deletedIds"`
		Failed     []struct {
			ClipID string `json:"clipId"`
			Code   string `json:"code"`
		} `json:"failed"`
	}
	res.JSON(t, &del)
	if len(del.DeletedIDs) != 1 || del.DeletedIDs[0] != c1 || len(del.Failed) != 2 {
		t.Fatalf("batch delete result = %+v", del)
	}
	if n := f.Count(`select count(*) from clip where id = $1`, c1); n != 0 {
		t.Fatal("batch-deleted clip survived")
	}

	spectest.CheckError(t, f.NewBrowser().Do("POST", "/api/v1/clips/batch-delete", map[string]any{"clipIds": []string{c2}}), "batchDeleteClips", 401, "unauthorized")
}

func TestGetClipETag304(t *testing.T) {
	f := newFixture(t)
	owner, ownerClient := f.NewUser(testutil.UserOptions{})
	id := f.clip(clipSeed{Author: owner.ID})

	res := spectest.Check(t, ownerClient.Get(clipPath(id)).Expect(t, 200), "getClip")
	etag := res.Header.Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("expected weak ETag, got %q", etag)
	}
	spectest.Check(t, ownerClient.Do("GET", clipPath(id), nil, "If-None-Match", etag).Expect(t, 304), "getClip")
}

func TestGetClipUploadDraftToken(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.NewUser(testutil.UserOptions{})
	admin, _ := f.NewUser(testutil.UserOptions{Role: "admin"})
	ownPrivate := f.clip(clipSeed{Author: admin.ID, Status: clips.StatusPending, Privacy: clips.PrivacyPrivate, Unpublished: true})
	otherPrivate := f.clip(clipSeed{Author: owner.ID, Privacy: clips.PrivacyPrivate})
	otherPublic := f.clip(clipSeed{Author: owner.ID})

	rawToken := auth.RandomToken(32)
	f.Exec(`insert into auth_session (token_hash, user_id, expires_at, client_kind, permissions, device_name)
		values ($1, $2, now() + interval '1 day', 'device', ARRAY['clips:upload_draft'], 'Rune')`,
		auth.HashToken(rawToken), admin.ID)

	device := *f.Client
	device.Header = http.Header{"Authorization": {"Bearer " + rawToken}}

	spectest.Check(t, device.Get(clipPath(ownPrivate)).Expect(t, 200), "getClip")
	// Even an admin's draft-only token cannot read another user's clips.
	spectest.CheckError(t, device.Get(clipPath(otherPrivate)), "getClip", 404, "not_found")
	spectest.CheckError(t, device.Get(clipPath(otherPublic)), "getClip", 404, "not_found")
	// Cannot mutate or delete clips.
	spectest.CheckError(t, device.Do("PATCH", clipPath(ownPrivate), map[string]any{"privacy": "public"}), "updateClip", 403, "forbidden")
	spectest.CheckError(t, device.Do("DELETE", clipPath(ownPrivate), nil), "deleteClip", 403, "forbidden")

	// Revoked Bearer token answers 401 instead of falling back to anonymous.
	f.Exec(`delete from auth_session where token_hash = $1`, auth.HashToken(rawToken))
	spectest.CheckError(t, device.Get(clipPath(ownPrivate)), "getClip", 401, "unauthorized")
}
