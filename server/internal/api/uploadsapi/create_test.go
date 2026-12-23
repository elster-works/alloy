package uploadsapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

func TestCreateClip(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	alice, c := f.NewUser(testutil.UserOptions{})
	bob := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	gameID := testutil.Value[string](t, f.Pool,
		`insert into game (source, name, name_key, slug) values ('custom', 'Test Game', 'test game', 'test-game') returning id`,
	)

	t.Run("video", func(t *testing.T) {
		clientID := "6F1C6F43-6C1D-4E83-9D43-6F6A5B6C7D8E"
		before := time.Now().Unix()
		res := spectest.Check(t, create(t, c, createBody{
			"clientClipId":     clientID,
			"filename":         "ignored.mp4",
			"contentType":      "video/mp4",
			"sizeBytes":        1234,
			"title":            "  Hello  ",
			"description":      "   ",
			"gameId":           gameID,
			"privacy":          "unlisted",
			"mentionedUserIds": []string{bob.ID, strings.ToUpper(bob.ID), alice.ID, "00000000-0000-4000-8000-000000000000"},
			"tags":             []string{"#Fun", "fun", "x-y z", "###"},
			"durationMs":       30000,
			"trimStartMs":      1000,
			"trimEndMs":        5000,
		}).Expect(t, http.StatusCreated), "createClip")
		var out struct {
			ClipID string `json:"clipId"`
			Ticket struct {
				ChunkSizeBytes int64     `json:"chunkSizeBytes"`
				ExpiresAt      time.Time `json:"expiresAt"`
			} `json:"ticket"`
		}
		res.JSON(t, &out)
		if out.ClipID != strings.ToLower(clientID) {
			t.Fatalf("clipId = %q", out.ClipID)
		}
		if out.Ticket.ChunkSizeBytes != storage.UploadPartSize {
			t.Fatalf("chunk = %d", out.Ticket.ChunkSizeBytes)
		}
		ttl := int64(f.cfg.Limits().UploadTTLSec)
		if exp := out.Ticket.ExpiresAt.Unix(); exp < before+ttl || exp > time.Now().Unix()+ttl || out.Ticket.ExpiresAt.Nanosecond() != 0 {
			t.Fatalf("expiresAt = %v", out.Ticket.ExpiresAt)
		}

		var (
			status, privacy, title, kind string
			description, game            *string
			trimStart, trimEnd           *int32
			cleanup                      time.Time
		)
		testutil.NoError(t, f.Pool.QueryRow(ctx,
			`select status, privacy, title, description, game, media_kind, trim_start_ms, trim_end_ms, upload_cleanup_at from clip where id = $1`,
			out.ClipID).Scan(&status, &privacy, &title, &description, &game, &kind, &trimStart, &trimEnd, &cleanup))
		if status != "pending" || privacy != "unlisted" || title != "Hello" || description != nil || kind != "video" ||
			game == nil || *game != "Test Game" || trimStart == nil || *trimStart != 1000 || trimEnd == nil || *trimEnd != 5000 ||
			!cleanup.Equal(out.Ticket.ExpiresAt) {
			t.Fatalf("row = %s %s %q %v %v %s %v %v %v", status, privacy, title, description, game, kind, trimStart, trimEnd, cleanup)
		}
		tags := testutil.Value[[]string](t, f.Pool, `select coalesce(array_agg(tag order by tag), '{}') from clip_tag where clip_id = $1`, out.ClipID)
		mentions := testutil.Value[[]string](t, f.Pool, `select coalesce(array_agg(mentioned_user_id::text), '{}') from clip_mention where clip_id = $1`, out.ClipID)
		if !slices.Equal(tags, []string{"fun", "xyz"}) || !slices.Equal(mentions, []string{bob.ID}) {
			t.Fatalf("tags = %v mentions = %v", tags, mentions)
		}
		ticket := f.ticket(out.ClipID)
		if ticket == nil || ticket.OwnerID != alice.ID || ticket.ExpectedBytes != 1234 || ticket.ContentType != "video/mp4" ||
			!strings.HasPrefix(ticket.StorageKey, "uploads/"+out.ClipID+"/") || !strings.HasSuffix(ticket.StorageKey, "/source.mp4") {
			t.Fatalf("ticket = %+v", ticket)
		}

		// The same id again is a conflict, whoever's it is.
		res = create(t, c, createBody{"clientClipId": clientID, "contentType": "video/mp4", "sizeBytes": 10, "title": "x"})
		spectest.Check(t, res.Expect(t, http.StatusConflict), "createClip")
		if res.ErrorCode() != "clip_id_conflict" {
			t.Fatalf("code = %s", res.ErrorCode())
		}
	})

	t.Run("screenshot defaults and staged type", func(t *testing.T) {
		for _, contentType := range []string{"image/webp", "image/png", "image/jpeg"} {
			id := createOK(t, c, createBody{
				"contentType": contentType, "sizeBytes": f.cfg.UploadLimits().ScreenshotMaxBytes,
				"title": "\u0085 shot \n", "description": " a ", "width": 100, "height": 50,
			})
			ok := testutil.Value[bool](t, f.Pool, `select media_kind = 'image' and privacy = 'public'
				and title = 'shot' and description = 'a' and trim_start_ms is null from clip where id = $1`, id)
			ticket := f.ticket(id)
			if !ok || ticket == nil || storage.ContentType(ticket.StorageKey) != contentType {
				t.Fatalf("unexpected defaults or staged type for %s: %+v", contentType, ticket)
			}
		}
	})

	t.Run("full-range trim", func(t *testing.T) {
		id := createOK(t, c, createBody{"contentType": "video/mp4", "sizeBytes": 1, "title": "t", "durationMs": 10000, "trimStartMs": 20, "trimEndMs": 9990})
		trimStart := testutil.Value[*int32](t, f.Pool, `select trim_start_ms from clip where id = $1`, id)
		if trimStart != nil {
			t.Fatalf("full-range trim stored %v", *trimStart)
		}
	})

	t.Run("validation", func(t *testing.T) {
		for name, body := range map[string]createBody{
			"blank title":       {"contentType": "video/mp4", "sizeBytes": 1, "title": "   "},
			"long title":        {"contentType": "video/mp4", "sizeBytes": 1, "title": strings.Repeat("é", 101)},
			"missing size":      {"contentType": "video/mp4", "title": "x"},
			"zero size":         {"contentType": "video/mp4", "sizeBytes": 0, "title": "x"},
			"bad type":          {"contentType": "video/webm", "sizeBytes": 1, "title": "x"},
			"bad privacy":       {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "privacy": "secret"},
			"bad mention":       {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "mentionedUserIds": []string{"nope"}},
			"too many tags":     {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "tags": slices.Repeat([]string{"a"}, 11)},
			"long tag":          {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "tags": []string{strings.Repeat("a", 52)}},
			"one-sided trim":    {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "trimStartMs": 0},
			"short trim":        {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "trimStartMs": 0, "trimEndMs": 999},
			"clamped trim":      {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "durationMs": 1500, "trimStartMs": 1000, "trimEndMs": 2500},
			"big screenshot":    {"contentType": "image/png", "sizeBytes": f.cfg.UploadLimits().ScreenshotMaxBytes + 1, "title": "x"},
			"screenshot pixels": {"contentType": "image/png", "sizeBytes": 1, "title": "x", "width": 10000, "height": 10000},
			"screenshot trim":   {"contentType": "image/jpeg", "sizeBytes": 1, "title": "x", "durationMs": 5},
			"fractional size":   {"contentType": "video/mp4", "sizeBytes": 1.5, "title": "x"},
		} {
			res := create(t, c, body)
			spectest.Check(t, res.Expect(t, http.StatusBadRequest), "createClip")
			if res.ErrorCode() != "validation_failed" {
				t.Errorf("%s: code = %s", name, res.ErrorCode())
			}
		}
		res := create(t, c, createBody{"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "gameId": "00000000-0000-4000-8000-000000000000"})
		spectest.Check(t, res.Expect(t, http.StatusBadRequest), "createClip")
		if res.ErrorCode() != "bad_request" || !strings.Contains(string(res.Body), "Unknown game") {
			t.Fatalf("unknown game: %s", res.Body)
		}
	})

	t.Run("auth", func(t *testing.T) {
		spectest.Check(t, create(t, f.Client, videoBody(1)).Expect(t, http.StatusUnauthorized), "createClip")
		_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
		spectest.Check(t, create(t, disabled, videoBody(1)).Expect(t, http.StatusForbidden), "createClip")
	})

	t.Run("account deletion", func(t *testing.T) {
		carol, cc := f.NewUser(testutil.UserOptions{})
		_, err := f.deletions.Run(t.Context(), carol.ID, func(context.Context) (bool, error) {
			res := create(t, cc, videoBody(1))
			spectest.Check(t, res.Expect(t, http.StatusConflict), "createClip")
			if res.ErrorCode() != "account_deletion_in_progress" {
				t.Fatalf("code = %s", res.ErrorCode())
			}
			return true, nil
		})
		testutil.NoError(t, err)
	})
}

func TestWebDraft(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	body := videoBody(10)
	body["privacy"] = "private"
	body["deferRenditions"] = true
	id := createOK(t, c, body)
	if !testutil.Value[bool](t, f.Pool, `select defer_renditions and privacy = 'private' from clip where id = $1`, id) {
		t.Fatal("web draft was not staged privately")
	}

	for _, invalid := range []createBody{
		{"privacy": "public"},
		{"privacy": "unlisted"},
		{"contentType": "image/png"},
		{"trimStartMs": 100, "trimEndMs": 1500},
		{"deferRenditions": nil},
	} {
		request := videoBody(10)
		request["privacy"] = "private"
		request["deferRenditions"] = true
		for field, value := range invalid {
			request[field] = value
		}
		spectest.Check(t, create(t, c, request).Expect(t, http.StatusBadRequest), "createClip")
	}
}

func TestCreateClipQuota(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	f.setQuota(alice.ID, 1000)

	// Exactly at the boundary fits; one byte more does not.
	createOK(t, c, videoBody(600))
	res := create(t, c, videoBody(401))
	spectest.Check(t, res.Expect(t, http.StatusRequestEntityTooLarge), "createClip")
	var body struct {
		Error struct {
			Code    string                              `json:"code"`
			Details uploads.StorageQuotaExceededDetails `json:"details"`
		} `json:"error"`
	}
	res.JSON(t, &body)
	if body.Error.Code != "storage_quota_exceeded" || body.Error.Details.UsedBytes != 600 || body.Error.Details.QuotaBytes != 1000 {
		t.Fatalf("body = %s", res.Body)
	}
	createOK(t, c, videoBody(400))
	// No staged key leaks from the refused create.
	tickets := f.Count(`select count(*) from upload_ticket where owner_id = $1`, alice.ID)
	if tickets != 2 {
		t.Fatalf("tickets = %d", tickets)
	}
}

func TestCreateClipConcurrentQuota(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	f.setQuota(alice.ID, 100)

	results := testutil.ConcurrentRequests(t, 6, func(int) (*testutil.Response, error) {
		return c.Request("POST", "/api/v1/clips", videoBody(60))
	})
	created := 0
	for _, res := range results {
		switch res.StatusCode {
		case http.StatusCreated:
			created++
		case http.StatusRequestEntityTooLarge:
		default:
			t.Fatalf("unexpected status %d: %s", res.StatusCode, res.Body)
		}
	}
	if created != 1 {
		t.Fatalf("%d creates fit a quota with room for one", created)
	}
}

func TestCreateClipRateLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	// The limiter runs before validation, so invalid bodies count too.
	for range 120 {
		create(t, c, createBody{}).Expect(t, http.StatusBadRequest)
	}
	res := create(t, c, videoBody(1))
	spectest.Check(t, res.Expect(t, http.StatusTooManyRequests), "createClip")
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// Per user: someone else is not limited.
	_, other := f.NewUser(testutil.UserOptions{})
	createOK(t, other, videoBody(1))
}

func TestCreateClipDedupAndResume(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})

	type createResp struct {
		ClipID string `json:"clipId"`
		Status string `json:"status"`
		Ticket *struct {
			ChunkSizeBytes int64     `json:"chunkSizeBytes"`
			ExpiresAt      time.Time `json:"expiresAt"`
			UploadedParts  []int64   `json:"uploadedParts"`
		} `json:"ticket"`
	}

	totalSize := storage.UploadPartSize + 100
	dedupKey := "sha256:0123456789abcdef0123456789abcdef"
	body := createBody{
		"dedupKey":    dedupKey,
		"contentType": "video/mp4",
		"sizeBytes":   totalSize,
		"title":       "Match highlight",
		"privacy":     "private",
	}

	var first createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusCreated), "createClip").JSON(t, &first)
	if testutil.Value[bool](t, f.Pool, `select defer_renditions from clip where id = $1`, first.ClipID) {
		t.Fatal("private web upload deferred renditions")
	}
	if first.Status != "pending" || first.Ticket == nil || len(first.Ticket.UploadedParts) != 0 {
		t.Fatalf("unexpected fresh create: %+v", first)
	}

	// Another user may reuse the same dedupKey without colliding.
	var bobResp createResp
	spectest.Check(t, create(t, bob, body).Expect(t, http.StatusCreated), "createClip").JSON(t, &bobResp)
	if bobResp.ClipID == first.ClipID {
		t.Fatal("dedupKey collided across users")
	}

	ticket := f.ticket(first.ClipID)
	if ticket == nil {
		t.Fatal("missing ticket")
	}
	part1 := bytes.Repeat([]byte{0x42}, int(storage.UploadPartSize))
	_, err := f.storage.Clips.WriteUploadPart(ticket.StorageKey, 1, storage.UploadPartSize, totalSize, bytes.NewReader(part1))
	testutil.NoError(t, err)

	var resumed createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusOK), "createClip").JSON(t, &resumed)
	if resumed.ClipID != first.ClipID || resumed.Status != "pending" || resumed.Ticket == nil ||
		!slices.Equal(resumed.Ticket.UploadedParts, []int64{1}) {
		t.Fatalf("unexpected resume response: %+v", resumed)
	}

	// Mismatched sizeBytes for the same dedupKey fails with 409 dedup_key_conflict.
	res := create(t, c, createBody{
		"dedupKey":    dedupKey,
		"contentType": "video/mp4",
		"sizeBytes":   totalSize + 1,
		"title":       "Match highlight",
	}).Expect(t, http.StatusConflict)
	spectest.Check(t, res, "createClip")
	if res.ErrorCode() != "dedup_key_conflict" {
		t.Fatalf("code = %q, want dedup_key_conflict", res.ErrorCode())
	}

	part2 := bytes.Repeat([]byte{0x24}, 100)
	c.Do("PUT", "/api/v1/clips/"+first.ClipID+"/upload/parts/2", bytes.NewReader(part2), "Content-Type", "application/octet-stream").Expect(t, http.StatusNoContent)
	c.Do("POST", "/api/v1/clips/"+first.ClipID+"/upload/complete", nil).Expect(t, http.StatusNoContent)

	var afterComplete createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusOK), "createClip").JSON(t, &afterComplete)
	if afterComplete.ClipID != first.ClipID || afterComplete.Status != "pending" || afterComplete.Ticket != nil {
		t.Fatalf("expected pending with null ticket after complete: %+v", afterComplete)
	}

	c.Do("POST", "/api/v1/clips/"+first.ClipID+"/finalize", nil).Expect(t, http.StatusOK)
	var afterFinalize createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusOK), "createClip").JSON(t, &afterFinalize)
	if afterFinalize.ClipID != first.ClipID || afterFinalize.Status != "processing" || afterFinalize.Ticket != nil {
		t.Fatalf("expected processing with null ticket after finalize: %+v", afterFinalize)
	}

	// Processing rewriting source_size_bytes must not break dedup matching.
	f.Exec(`update clip set status = 'ready', source_size_bytes = 999 where id = $1`, first.ClipID)
	var afterReady createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusOK), "createClip").JSON(t, &afterReady)
	if afterReady.ClipID != first.ClipID || afterReady.Status != "ready" || afterReady.Ticket != nil {
		t.Fatalf("expected ready with null ticket after remux: %+v", afterReady)
	}

	// Failed clips do not block retries with the same dedupKey.
	f.Exec(`update clip set status = 'failed' where id = $1`, first.ClipID)
	var retried createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusCreated), "createClip").JSON(t, &retried)
	if retried.ClipID == first.ClipID || retried.Status != "pending" || retried.Ticket == nil {
		t.Fatalf("expected fresh clip after failure: %+v", retried)
	}

	// Expired pending clip is cleaned inline so retry succeeds immediately.
	f.Exec(`update clip set upload_cleanup_at = now() - interval '1 minute' where id = $1`, retried.ClipID)
	f.Exec(`update upload_ticket set expires_at = now() - interval '1 minute' where target_id = $1`, retried.ClipID)
	var afterExpiry createResp
	spectest.Check(t, create(t, c, body).Expect(t, http.StatusCreated), "createClip").JSON(t, &afterExpiry)
	if afterExpiry.ClipID == retried.ClipID || f.clipStatus(retried.ClipID) != "" {
		t.Fatalf("expected expired pending clip to be cleaned inline: %+v", afterExpiry)
	}
}

func TestUploadDraftDeviceToken(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, _ := f.NewUser(testutil.UserOptions{})

	rawToken := auth.RandomToken(32)
	f.Exec(`insert into auth_session (token_hash, user_id, expires_at, client_kind, permissions, device_name)
		values ($1, $2, now() + interval '1 day', 'device', ARRAY['clips:upload_draft'], 'Rune')`,
		auth.HashToken(rawToken), alice.ID)

	device := *f.Client
	device.Header = http.Header{"Authorization": {"Bearer " + rawToken}}

	for _, privacy := range []string{"public", "unlisted"} {
		res := create(t, &device, createBody{
			"contentType": "video/mp4",
			"sizeBytes":   10,
			"title":       "Draft",
			"privacy":     privacy,
		}).Expect(t, http.StatusForbidden)
		spectest.Check(t, res, "createClip")
		if res.ErrorCode() != "upload_scope_private_only" {
			t.Fatalf("privacy=%s code=%q", privacy, res.ErrorCode())
		}
	}

	var created struct {
		ClipID string `json:"clipId"`
		Status string `json:"status"`
	}
	spectest.Check(t, create(t, &device, createBody{
		"dedupKey":    "rune:rec-1",
		"contentType": "video/mp4",
		"sizeBytes":   10,
		"title":       "Auto recording",
	}).Expect(t, http.StatusCreated), "createClip").JSON(t, &created)
	if got := testutil.Value[string](t, f.Pool, `select privacy from clip where id = $1`, created.ClipID); got != "private" {
		t.Fatalf("privacy = %q, want private", got)
	}

	if !testutil.Value[bool](t, f.Pool, `select defer_renditions from clip where id = $1`, created.ClipID) {
		t.Fatal("device draft did not defer renditions")
	}

	for _, body := range []createBody{
		{"contentType": "video/mp4", "sizeBytes": 10, "title": "Cut", "trimStartMs": 100, "trimEndMs": 1500},
		{"contentType": "image/png", "sizeBytes": 10, "title": "Screenshot"},
	} {
		id := createOK(t, &device, body)
		if testutil.Value[bool](t, f.Pool, `select defer_renditions from clip where id = $1`, id) {
			t.Fatalf("unexpected deferral for %v", body)
		}
	}

	device.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/1", bytes.NewReader(bytes.Repeat([]byte{1}, 10)), "Content-Type", "application/octet-stream").Expect(t, http.StatusNoContent)
	device.Do("GET", "/api/v1/clips/"+created.ClipID+"/upload", nil).Expect(t, http.StatusOK)
	device.Do("POST", "/api/v1/clips/"+created.ClipID+"/upload/complete", nil).Expect(t, http.StatusNoContent)
	device.Do("POST", "/api/v1/clips/"+created.ClipID+"/finalize", nil).Expect(t, http.StatusOK)

	// upload_draft token stuffed into a cookie is rejected.
	asCookie := f.NewBrowser(&http.Cookie{Name: auth.SessionCookie, Value: rawToken, Path: "/"})
	create(t, asCookie, createBody{
		"contentType": "video/mp4",
		"sizeBytes":   10,
		"title":       "Cookie attempt",
		"privacy":     "private",
	}).Expect(t, http.StatusUnauthorized)

	// Non-upload-draft route is rejected with 403.
	device.Do("POST", "/api/v1/clips/"+created.ClipID+"/poster", map[string]any{"timeMs": 0}).Expect(t, http.StatusForbidden)
}

func TestPendingUploadPreview(t *testing.T) {
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	body := videoBody(3)
	encode := func(width int) string {
		var b bytes.Buffer
		testutil.NoError(t, jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, 90)), nil))
		b.WriteString("discard this metadata")
		return base64.StdEncoding.EncodeToString(b.Bytes())
	}
	for _, bad := range []string{"not jpeg", encode(321), strings.Repeat("x", 32769)} {
		body["previewJpeg"] = bad
		create(t, c, body).Expect(t, 400)
	}
	body["previewJpeg"] = encode(160)
	id := createOK(t, c, body)
	preview := testutil.Value[[]byte](t, f.Pool, "select preview_jpeg from upload_ticket where target_id=$1", id)
	if bytes.Contains(preview, []byte("discard")) {
		t.Fatal("untrusted trailer retained")
	}
	_, err := jpeg.Decode(bytes.NewReader(preview))
	testutil.NoError(t, err)
	row, err := clips.QueueClipByID(t.Context(), f.Pool, id)
	testutil.NoError(t, err)
	if !row.HasThumb || row.ThumbVersion == nil {
		t.Fatal("missing queue preview")
	}
	putPart(c, id, 1, []byte("abc")).Expect(t, 204)
	c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, 204)
	if f.Count("select count(*) from upload_ticket where preview_jpeg is not null") != 0 {
		t.Fatal("temporary preview retained")
	}
}
