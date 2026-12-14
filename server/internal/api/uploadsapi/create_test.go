package uploadsapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/testutil"
	"github.com/zekurio/alloy/server/internal/uploads"
)

func TestCreateClip(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	alice, c := f.NewUser(testutil.UserOptions{})
	bob := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	gameID := testutil.Value[string](t, f.Pool,
		`insert into game (source, name, slug) values ('custom', 'Test Game', 'test-game') returning id`,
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
			"null description":  {"contentType": "video/mp4", "sizeBytes": 1, "title": "x", "description": nil},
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
