package server_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// account is a signed-in browser and the passkey it signs in with.
type account struct {
	c        *testutil.Client
	auth     *authenticator
	id       string
	username string
}

// transcodeTimeout bounds one media run on the tiny inputs, with headroom
// for a loaded machine and the race detector.
const transcodeTimeout = 90 * time.Second

// setupAdmin runs first-run setup: presents the setup token and signs up the
// first admin with a passkey.
func (x *e2e) setupAdmin(t *testing.T, username string) *account {
	t.Helper()
	b := x.browser()

	var status struct {
		Mode          *string `json:"mode"`
		TokenRequired bool    `json:"tokenRequired"`
	}
	spectest.Check(t, b.Get("/api/v1/setup").Expect(t, 200), "getSetupStatus").JSON(t, &status)
	if status.Mode == nil || *status.Mode != "passkey" || !status.TokenRequired {
		t.Fatalf("setup status before setup: %+v", status)
	}

	// Without the setup token nobody may create the admin.
	spectest.Check(t, b.Do("POST", "/api/v1/auth/passkey/sign-up/options",
		map[string]any{"username": username}).Expect(t, 403), "startPasskeySignUp")
	spectest.Check(t, b.Do("POST", "/api/v1/setup/verify",
		map[string]any{"token": "not-the-token"}).Expect(t, 400), "verifySetupToken")

	res := spectest.Check(t, b.Do("POST", "/api/v1/setup/verify",
		map[string]any{"token": "  " + e2eSetupToken + " "}).Expect(t, 200), "verifySetupToken")
	if c := cookieOf(res, "alloy_setup_access"); c == nil || c.Path != "/api" || !c.HttpOnly || c.MaxAge != 3600 {
		t.Fatalf("setup access cookie: %+v", c)
	}
	res.JSON(t, &status)
	if status.TokenRequired {
		t.Fatalf("token still required after verify: %s", res.Body)
	}

	acct := x.signUpWith(t, b, username, nil)
	if acct.c == nil {
		t.FailNow()
	}
	spectest.Check(t, b.Get("/api/v1/setup").Expect(t, 200), "getSetupStatus").JSON(t, &status)
	if status.Mode != nil {
		t.Fatalf("setup mode after the first admin: %q", *status.Mode)
	}
	// Setup is over: the token no longer works.
	spectest.Check(t, x.browser().Do("POST", "/api/v1/setup/verify",
		map[string]any{"token": e2eSetupToken}).Expect(t, 409), "verifySetupToken")
	return acct
}

// signUp creates an account with a passkey on a new browser.
func (x *e2e) signUp(t *testing.T, username string) *account {
	t.Helper()
	return x.signUpWith(t, x.browser(), username, nil)
}

func (x *e2e) signUpWith(t *testing.T, b *testutil.Client, username string, a *authenticator) *account {
	t.Helper()
	if a == nil {
		a = newAuthenticator(t)
	}
	opts := ceremonyOf(t, spectest.Check(t, b.Do("POST", "/api/v1/auth/passkey/sign-up/options",
		map[string]any{"username": username}).Expect(t, 200), "startPasskeySignUp"))
	res := spectest.Check(t, b.Do("POST", "/api/v1/auth/passkey/sign-up/verify",
		spectest.Request(t, "finishPasskeySignUp", a.register(opts))).Expect(t, 200), "finishPasskeySignUp")
	var s sessionBody
	res.JSON(t, &s)
	session := cookieOf(res, "alloy_session")
	if session == nil || !session.HttpOnly || session.Path != "/" || session.MaxAge != 34560000 || session.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie: %+v", session)
	}
	if c := cookieOf(res, "alloy_is_authenticated"); c == nil || c.HttpOnly || c.Value != "true" {
		t.Fatalf("is-authenticated cookie: %+v", c)
	}
	if s.User.Username != username || s.Session.UserID != s.User.ID {
		t.Fatalf("sign-up session: %s", res.Body)
	}
	who := x.whoami(t, b)
	if who == nil || who.User.ID != s.User.ID {
		t.Fatalf("session after sign-up: %+v", who)
	}
	return &account{c: b, auth: a, id: s.User.ID, username: username}
}

// signIn runs a passkey sign-in on a new browser and returns the response
// to the verify call.
func (x *e2e) signIn(t *testing.T, a *authenticator) (*testutil.Client, *testutil.Response) {
	t.Helper()
	b := x.browser()
	opts := ceremonyOf(t, spectest.Check(t, b.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil).Expect(t, 200), "startPasskeySignIn"))
	res := b.Do("POST", "/api/v1/auth/passkey/sign-in/verify", a.assert(t, opts))
	spectest.Check(t, res, "finishPasskeySignIn")
	return b, res
}

func (x *e2e) whoami(t *testing.T, c *testutil.Client) *sessionBody {
	t.Helper()
	res := spectest.Check(t, c.Get("/api/v1/auth/session").Expect(t, 200), "getSession")
	if strings.TrimSpace(string(res.Body)) == "null" {
		return nil
	}
	var s sessionBody
	res.JSON(t, &s)
	return &s
}

// getClip reads a clip as c.
func getClip(t *testing.T, c *testutil.Client, id string) clipBody {
	t.Helper()
	var clip clipBody
	spectest.Check(t, c.Get("/api/v1/clips/"+id).Expect(t, 200), "getClip").JSON(t, &clip)
	return clip
}

// uploadClip runs the upload protocol (create, parts, complete, finalize)
// and returns the finalized clip.
func uploadClip(t *testing.T, c *testutil.Client, data []byte, contentType string, meta map[string]any) clipBody {
	t.Helper()
	body := map[string]any{"contentType": contentType, "sizeBytes": len(data), "title": "untitled"}
	for k, v := range meta {
		body[k] = v
	}
	var created struct {
		ClipID string `json:"clipId"`
		Ticket struct {
			ChunkSizeBytes int    `json:"chunkSizeBytes"`
			ExpiresAt      string `json:"expiresAt"`
		} `json:"ticket"`
	}
	spectest.Check(t, c.Do("POST", "/api/v1/clips", spectest.Request(t, "createClip", body)).Expect(t, 201), "createClip").JSON(t, &created)
	if created.Ticket.ChunkSizeBytes <= 0 {
		t.Fatalf("ticket without a chunk size: %+v", created)
	}
	pending := getClip(t, c, created.ClipID)
	if pending.Status != "pending" {
		t.Fatalf("new clip: %s", pending.state())
	}
	chunk := created.Ticket.ChunkSizeBytes
	for part, off := 1, 0; off < len(data); part, off = part+1, off+chunk {
		end := min(off+chunk, len(data))
		spectest.Check(t, c.Do("PUT", fmt.Sprintf("/api/v1/clips/%s/upload/parts/%d", created.ClipID, part),
			data[off:end], "Content-Type", "application/octet-stream").Expect(t, 204), "uploadClipPart")
	}
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+created.ClipID+"/upload/complete", nil).Expect(t, 204), "completeClipUpload")
	// Completing is idempotent.
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+created.ClipID+"/upload/complete", nil).Expect(t, 204), "completeClipUpload")
	var clip clipBody
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+created.ClipID+"/finalize", nil).Expect(t, 200), "finalizeClip").JSON(t, &clip)
	if clip.Status != "processing" {
		t.Fatalf("finalized clip: %s", clip.state())
	}
	return clip
}

// waitSettled polls the clip as its owner until it is ready with no encode
// work left, and fails on a processing failure.
func waitSettled(t *testing.T, c *testutil.Client, id string) clipBody {
	t.Helper()
	var clip clipBody
	eventually(t, transcodeTimeout, "clip "+id+" to finish processing", func() (bool, string) {
		clip = getClip(t, c, id)
		if clip.Status == "failed" {
			t.Fatalf("clip processing failed: %s", clip.state())
		}
		return clip.Status == "ready" && !clip.EncodeActive, clip.state()
	})
	return clip
}

// fetch GETs a media URL and checks it against the spec.
func fetch(t *testing.T, c *testutil.Client, path, operationID string, status int, headers ...string) *testutil.Response {
	t.Helper()
	return spectest.Check(t, c.Get(path, headers...).Expect(t, status), operationID)
}

// queueEvent is the data of upsert, progress and remove events.
type queueEvent struct {
	Type           string `json:"type"`
	ID             string `json:"id"`
	EncodeProgress int    `json:"encodeProgress"`
	Clip           *struct {
		ID             string  `json:"id"`
		Status         string  `json:"status"`
		EncodeActive   bool    `json:"encodeActive"`
		EncodeProgress int     `json:"encodeProgress"`
		HasThumb       bool    `json:"hasThumb"`
		ThumbVersion   *string `json:"thumbVersion"`
		GameSlug       *string `json:"gameSlug"`
	} `json:"clip"`
}

func decodeQueueEvent(t *testing.T, ev sseEvent) queueEvent {
	t.Helper()
	var q queueEvent
	if err := json.Unmarshal([]byte(ev.Data), &q); err != nil {
		t.Fatalf("decode %s event %q: %v", ev.Name, ev.Data, err)
	}
	if q.Type != ev.Name {
		t.Fatalf("event %q carries type %q", ev.Name, q.Type)
	}
	if q.Type == "upsert" {
		var raw struct {
			Clip json.RawMessage `json:"clip"`
		}
		json.Unmarshal([]byte(ev.Data), &raw) //nolint:errcheck
		requireKeys(t, "QueueClip", raw.Clip, queueClipKeys...)
	}
	return q
}

// queueClipKeys are the required properties of QueueClip in the spec.
var queueClipKeys = []string{"id", "title", "status", "encodeActive", "encodeProgress", "encodeStage", "encodeTier",
	"encodeTierIndex", "encodeTierCount", "failureReason", "hasThumb", "thumbVersion", "thumbBlurHash",
	"createdAt", "updatedAt", "gameId", "gameSlug"}

// requireKeys fails unless the JSON object raw has every key. It stands in
// for a schema check where the spectest kit has no operation to check
// against (event stream data, webhook bodies).
func requireKeys(t *testing.T, what string, raw json.RawMessage, keys ...string) {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("%s is not a JSON object: %s", what, raw)
	}
	for _, key := range keys {
		if _, ok := obj[key]; !ok {
			t.Errorf("%s lacks required %q: %s", what, key, raw)
		}
	}
}

// clipEvent matches queue events about clip id.
func clipEvent(t *testing.T, id string, match func(queueEvent) bool) func(sseEvent) bool {
	return func(ev sseEvent) bool {
		switch ev.Name {
		case "upsert", "progress", "remove":
		default:
			return false
		}
		q := decodeQueueEvent(t, ev)
		if (q.Clip != nil && q.Clip.ID != id) || (q.Clip == nil && q.ID != id) {
			return false
		}
		return match(q)
	}
}

func createGame(t *testing.T, admin *testutil.Client, name string) (id, slug string) {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	form.WriteField("name", name) //nolint:errcheck
	form.Close()
	res := spectest.Check(t, admin.Do("POST", "/api/v1/admin/games", buf.Bytes(),
		"Content-Type", form.FormDataContentType()).Expect(t, 201), "createAdminGame")
	var game struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}
	res.JSON(t, &game)
	if game.ID == "" || game.Slug == "" {
		t.Fatalf("created game: %s", res.Body)
	}
	return game.ID, game.Slug
}

func (x *e2e) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := x.app.DB.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

// TestEndToEnd drives one instance from first-run setup through uploads,
// media processing, sharing, edits and account lifecycle, the way the web
// client would. The steps share state, so a failed step that later steps
// need stops the test.
func TestEndToEnd(t *testing.T) {
	outer := t
	x := newE2E(t, nil)
	video := readInput(t, "video.mp4")
	shot := readInput(t, "shot.png")

	var (
		admin, alice, bob *account
		gameID, gameSlug  string
		hook              = newWebhookReceiver(t)
		hookSecret        = "e2e-webhook-secret"
		queue             *sseStream
		clip              clipBody // alice's video
		sourceBytes       []byte
		daveAuth          *authenticator
	)
	step := func(name string, fn func(t *testing.T)) {
		if !t.Run(name, fn) {
			t.FailNow()
		}
	}

	step("first-run setup creates the admin", func(t *testing.T) {
		admin = x.setupAdmin(t, "root")
		who := x.whoami(t, admin.c)
		if who.User.Role != "admin" || who.User.Status != "active" {
			t.Fatalf("first account: %+v", who.User)
		}
		spectest.Check(t, admin.c.Get("/api/v1/admin/config").Expect(t, 200), "getAdminConfig")
	})

	step("sign-up is closed until an admin opens it", func(t *testing.T) {
		expectCode(t, spectest.Check(t, x.browser().Do("POST", "/api/v1/auth/passkey/sign-up/options",
			map[string]any{"username": "alice"}), "startPasskeySignUp"), 400, "bad_request")

		// State-changing requests must be same-origin.
		body := map[string]any{"openRegistrations": true}
		crossSite := admin.c.As(sessionCookieOf(t, admin.c))
		crossSite.Header.Set("Sec-Fetch-Site", "cross-site")
		spectest.Check(t, crossSite.Do("PATCH", "/api/v1/admin/config/auth", body).Expect(t, 403), "updateAdminAuthConfig")
		foreign := admin.c.As(sessionCookieOf(t, admin.c))
		foreign.Header.Del("Sec-Fetch-Site")
		spectest.Check(t, foreign.Do("PATCH", "/api/v1/admin/config/auth", body, "Origin", "https://evil.example").Expect(t, 403), "updateAdminAuthConfig")
		// A plain non-browser client (no fetch metadata, no Origin) passes.
		spectest.Check(t, foreign.Do("PATCH", "/api/v1/admin/config/auth", body).Expect(t, 200), "updateAdminAuthConfig")
	})

	step("users sign up and sign back in with their passkeys", func(t *testing.T) {
		alice = x.signUp(t, "alice")
		bob = x.signUp(t, "bob")
		spectest.Check(t, x.browser().Do("POST", "/api/v1/auth/passkey/sign-up/options",
			map[string]any{"username": "me"}).Expect(t, 400), "startPasskeySignUp")

		// Signing out ends the session server-side, not just in the jar.
		cookie := sessionCookieOf(t, alice.c)
		res := spectest.Check(t, alice.c.Do("DELETE", "/api/v1/auth/session", nil).Expect(t, 204), "signOut")
		if c := cookieOf(res, "alloy_session"); c == nil || c.MaxAge >= 0 {
			t.Fatalf("sign-out did not clear the session cookie: %v", res.Header.Values("Set-Cookie"))
		}
		if who := x.whoami(t, alice.c.As(cookie)); who != nil {
			t.Fatalf("signed-out session still answers: %+v", who)
		}

		b, res := x.signIn(t, alice.auth)
		res.Expect(t, 200)
		var s sessionBody
		res.JSON(t, &s)
		if s.User.ID != alice.id {
			t.Fatalf("signed in as %s, want %s", s.User.ID, alice.id)
		}
		alice.c = b
		if who := x.whoami(t, alice.c); who == nil || who.User.ID != alice.id {
			t.Fatalf("session after sign-in: %+v", who)
		}
	})

	step("admin creates a game and a signed webhook", func(t *testing.T) {
		gameID, gameSlug = createGame(t, admin.c, "E2E Quest")
		res := spectest.Check(t, admin.c.Do("POST", "/api/v1/admin/webhooks", spectest.Request(t, "createAdminWebhook", map[string]any{
			"name": "receiver", "provider": "generic", "url": hook.srv.URL + "/hook", "secret": hookSecret,
		})).Expect(t, 201), "createAdminWebhook")
		var wh struct {
			ID        string `json:"id"`
			SecretSet bool   `json:"secretSet"`
		}
		res.JSON(t, &wh)
		if !wh.SecretSet {
			t.Fatalf("webhook: %s", res.Body)
		}
		var result struct {
			OK bool `json:"ok"`
		}
		spectest.Check(t, admin.c.Do("POST", "/api/v1/admin/webhooks/"+wh.ID+"/test", nil).Expect(t, 200), "testAdminWebhook").JSON(t, &result)
		if !result.OK {
			t.Fatalf("webhook test failed")
		}
		tests := hook.byEvent("test")
		if len(tests) != 1 {
			t.Fatalf("receiver got %d test deliveries", len(tests))
		}
		if got, want := tests[0].Header.Get("X-Alloy-Signature"), signatureOf(hookSecret, tests[0].Body); got != want {
			t.Fatalf("test signature %q, want %q", got, want)
		}
		// The first announcement fails and is retried.
		hook.failNext("clip.published", 1)
		// Regular users cannot manage webhooks.
		spectest.Check(t, bob.c.Get("/api/v1/admin/webhooks").Expect(t, 403), "listAdminWebhooks")
	})

	step("upload a video and watch it process", func(t *testing.T) {
		// The stream outlives this step; later steps read it.
		queue = openStream(outer, alice.c, "/api/v1/me/clip-queue/events")
		if ct := queue.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("event stream content type %q", ct)
		}
		if cc := queue.Header.Get("Cache-Control"); cc != "no-cache, no-transform" {
			t.Fatalf("event stream Cache-Control %q", cc)
		}
		first, _ := queue.next(t, 10*time.Second)
		if first.Name != "snapshot" || strings.TrimSpace(first.Data) != "[]" {
			t.Fatalf("first event: %s %q, want an empty snapshot", first.Name, first.Data)
		}

		clip = uploadClip(t, alice.c, video, "video/mp4", map[string]any{
			"title": "Ace clutch round", "description": "e2e upload", "gameId": gameID,
			"tags": []string{"#E2E", "clutch"}, "durationMs": 3000, "width": 256, "height": 144,
		})
		// The clip is the owner's alone until it is ready.
		spectest.Check(t, bob.c.Get("/api/v1/clips/"+clip.ID).Expect(t, 404), "getClip")
		clip = waitSettled(t, alice.c, clip.ID)

		if clip.MediaKind != "video" || clip.Privacy != "public" || clip.PublishedAt == nil || clip.ThumbVersion == nil ||
			clip.WaveformVersion == nil || clip.SourceVersion == nil || clip.PlaybackContentType != "video/mp4" {
			t.Fatalf("ready clip: %+v", clip)
		}
		if clip.Width == nil || *clip.Width != 256 || clip.Height == nil || *clip.Height != 144 {
			t.Fatalf("ready clip dimensions: %v x %v", clip.Width, clip.Height)
		}
		if clip.DurationMs == nil || *clip.DurationMs < 2800 || *clip.DurationMs > 3200 {
			t.Fatalf("ready clip duration: %v", clip.DurationMs)
		}
		if clip.GameID == nil || *clip.GameID != gameID || !contains(clip.Tags, "e2e") || !contains(clip.Tags, "clutch") {
			t.Fatalf("ready clip game/tags: %v %v", clip.GameID, clip.Tags)
		}
		for _, name := range []string{"144p10", "144p5"} {
			if _, ok := clip.rendition(name); !ok {
				t.Fatalf("rendition %s missing: %+v", name, clip.Renditions)
			}
		}
		if len(clip.Renditions) != 2 {
			t.Fatalf("renditions: %+v", clip.Renditions)
		}
	})

	step("the queue stream reported the upload", func(t *testing.T) {
		events := queue.waitFor(t, 10*time.Second, "a settled upsert", clipEvent(t, clip.ID, func(q queueEvent) bool {
			return q.Type == "upsert" && q.Clip.Status == "ready" && !q.Clip.EncodeActive
		}))
		statuses := []string{}
		lastProgress := -1
		for _, ev := range events {
			if ev.Name == "heartbeat" {
				continue
			}
			q := decodeQueueEvent(t, ev)
			switch q.Type {
			case "upsert":
				if q.Clip.ID != clip.ID {
					continue
				}
				if len(statuses) == 0 || statuses[len(statuses)-1] != q.Clip.Status {
					statuses = append(statuses, q.Clip.Status)
				}
			case "progress":
				if q.ID != clip.ID {
					continue
				}
				if q.EncodeProgress < lastProgress || q.EncodeProgress > 100 {
					t.Errorf("progress went from %d to %d", lastProgress, q.EncodeProgress)
				}
				lastProgress = q.EncodeProgress
			case "remove":
				t.Errorf("unexpected remove event for the clip")
			}
		}
		want := []string{"pending", "processing", "ready"}
		if strings.Join(statuses, ",") != strings.Join(want, ",") {
			t.Errorf("queue statuses %v, want %v; events: %s", statuses, want, queue.history())
		}
		// A new stream starts from a snapshot that holds the clip.
		again := openStream(t, alice.c, "/api/v1/me/clip-queue/events")
		snap, _ := again.next(t, 10*time.Second)
		var items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(snap.Data), &items); snap.Name != "snapshot" || err != nil || len(items) != 1 ||
			items[0].ID != clip.ID || items[0].Status != "ready" {
			t.Fatalf("snapshot: %s %s (%v)", snap.Name, snap.Data, err)
		}
		again.close()
		// Other users cannot open someone's queue; anonymous callers get 401.
		spectest.Check(t, x.browser().Get("/api/v1/me/clip-queue/events").Expect(t, 401), "streamClipQueueEvents")
	})

	step("the clip's media answers", func(t *testing.T) {
		anon := x.browser()
		src := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/source?v="+*clip.SourceVersion, "getClipSource", 200)
		sourceBytes = src.Body
		etag := src.Header.Get("ETag")
		if src.Header.Get("Content-Type") != "video/mp4" || etag != `"src-`+*clip.SourceVersion+`"` ||
			!strings.HasPrefix(src.Header.Get("Cache-Control"), "public") || len(src.Body) == 0 {
			t.Fatalf("source headers %v (%d bytes)", src.Header, len(src.Body))
		}
		part := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 206, "Range", "bytes=10-109")
		if want := fmt.Sprintf("bytes 10-109/%d", len(src.Body)); part.Header.Get("Content-Range") != want ||
			!bytes.Equal(part.Body, src.Body[10:110]) {
			t.Fatalf("range: Content-Range %q (want %q), %d bytes", part.Header.Get("Content-Range"), want, len(part.Body))
		}
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 304, "If-None-Match", etag)
		res := spectest.Check(t, anon.Get("/api/v1/clips/"+clip.ID+"/media/source", "Range", fmt.Sprintf("bytes=%d-", len(src.Body))), "getClipSource")
		if res.StatusCode != 416 || res.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", len(src.Body)) {
			t.Fatalf("unsatisfiable range: %d %q", res.StatusCode, res.Header.Get("Content-Range"))
		}

		for _, r := range clip.Renditions {
			full := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/renditions/"+r.Name+"?v="+r.Version, "getClipRendition", 200)
			if full.Header.Get("ETag") != `"rnd-`+r.Version+`"` || full.Header.Get("Content-Type") != "video/mp4" || len(full.Body) < 100 {
				t.Fatalf("rendition %s: %v (%d bytes)", r.Name, full.Header, len(full.Body))
			}
			tail := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/renditions/"+r.Name, "getClipRendition", 206, "Range", "bytes=-50")
			if !bytes.Equal(tail.Body, full.Body[len(full.Body)-50:]) {
				t.Fatalf("rendition %s suffix range mismatch", r.Name)
			}
		}
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/renditions/9999p", "getClipRendition", 404)

		thumb := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/thumbnail?v="+*clip.ThumbVersion, "getClipThumbnail", 200)
		if thumb.Header.Get("Content-Type") != "image/jpeg" || thumb.Header.Get("ETag") != `"thumb1-`+*clip.ThumbVersion+`"` {
			t.Fatalf("thumbnail headers: %v", thumb.Header)
		}
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/thumbnail", "getClipThumbnail", 304, "If-None-Match", thumb.Header.Get("ETag"))
		small := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/thumbnail?w=320", "getClipThumbnail", 200)
		if ct := small.Header.Get("Content-Type"); ct != "image/webp" && ct != "image/jpeg" {
			t.Fatalf("thumbnail variant content type %q", ct)
		}

		dl := fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/download", "downloadClip", 200)
		if cd := dl.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="Ace_clutch_round.mp4"`) ||
			!bytes.Equal(dl.Body, src.Body) {
			t.Fatalf("download: Content-Disposition %q, %d bytes", cd, len(dl.Body))
		}

		// The waveform and the original are the owner's only.
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/waveform", "getClipWaveform", 404)
		fetch(t, bob.c, "/api/v1/clips/"+clip.ID+"/media/original", "getClipOriginal", 404)
		wave := fetch(t, alice.c, "/api/v1/clips/"+clip.ID+"/media/waveform?v="+*clip.WaveformVersion, "getClipWaveform", 200)
		if wave.Header.Get("Content-Type") != "audio/mp4" || len(wave.Body) == 0 {
			t.Fatalf("waveform: %v", wave.Header)
		}
		orig := fetch(t, alice.c, "/api/v1/clips/"+clip.ID+"/media/original", "getClipOriginal", 200)
		if clip.SourceSizeBytes == nil || int64(len(orig.Body)) != *clip.SourceSizeBytes {
			t.Fatalf("original is %d bytes, sourceSizeBytes %v", len(orig.Body), clip.SourceSizeBytes)
		}
		anon.Get("/api/clips/"+clip.ID+"/thumbnail").Expect(t, 404)
	})

	step("the clip is listed everywhere it belongs", func(t *testing.T) {
		anon := x.browser()
		if ids := listIDs(t, anon, "/api/v1/feed", "listFeed"); !contains(ids, clip.ID) {
			t.Errorf("feed: %v", ids)
		}
		if ids := listIDs(t, anon, "/api/v1/feed?filter=game&gameId="+gameID, "listFeed"); len(ids) != 1 || ids[0] != clip.ID {
			t.Errorf("game feed: %v", ids)
		}
		if ids := listIDs(t, anon, "/api/v1/users/alice/clips", "listUserClips"); !contains(ids, clip.ID) {
			t.Errorf("profile clips: %v", ids)
		}
		if ids := listIDs(t, anon, "/api/v1/tags/e2e/clips", "listTagClips"); !contains(ids, clip.ID) {
			t.Errorf("tag clips: %v", ids)
		}
		var profile struct {
			Counts map[string]any `json:"counts"`
		}
		spectest.Check(t, anon.Get("/api/v1/users/alice").Expect(t, 200), "getUserProfile").JSON(t, &profile)

		var game struct {
			ID        string `json:"id"`
			ClipCount int    `json:"clipCount"`
		}
		spectest.Check(t, anon.Get("/api/v1/games/"+gameSlug).Expect(t, 200), "getGame").JSON(t, &game)
		if game.ID != gameID || game.ClipCount != 1 {
			t.Errorf("game: %+v", game)
		}
		if ids := listIDs(t, anon, "/api/v1/games", "listGames"); !contains(ids, gameID) {
			t.Errorf("games directory: %v", ids)
		}

		var found struct {
			Clips []struct {
				ID string `json:"id"`
			} `json:"clips"`
			Games []struct {
				ID string `json:"id"`
			} `json:"games"`
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
		}
		spectest.Check(t, anon.Get("/api/v1/search?q=clutch").Expect(t, 200), "search").JSON(t, &found)
		if len(found.Clips) != 1 || found.Clips[0].ID != clip.ID {
			t.Errorf("search clips: %+v", found.Clips)
		}
		spectest.Check(t, anon.Get("/api/v1/search?q=E2E%20Quest").Expect(t, 200), "search").JSON(t, &found)
		if len(found.Games) == 0 || found.Games[0].ID != gameID {
			t.Errorf("search games: %+v", found.Games)
		}
		spectest.Check(t, anon.Get("/api/v1/search?q=alic").Expect(t, 200), "search").JSON(t, &found)
		if len(found.Users) != 1 || found.Users[0].Username != "alice" {
			t.Errorf("search users: %+v", found.Users)
		}
	})

	step("the permalink page carries the clip's link preview", func(t *testing.T) {
		anon := x.browser()
		permalink := "/games/" + gameSlug + "/clips/" + clip.ID
		page := anon.Get(permalink).Expect(t, 200)
		html := string(page.Body)
		og, _ := clip.rendition("144p10")
		for _, want := range []string{
			`<title>Ace clutch round | alloy</title>`,
			`<meta property="og:title" content="Ace clutch round" />`,
			`<meta property="og:site_name" content="alice on alloy" />`,
			`<meta property="og:video" content="` + e2ePublicURL + `/api/v1/clips/` + clip.ID + `/media/renditions/144p10?v=` + og.Version + `" />`,
			`globalThis.__ALLOY_PUBLIC_CONFIG__={`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("permalink page lacks %s\n%s", want, html)
			}
		}
		if strings.Contains(html, `content="alloy" />`) || strings.Contains(html, "__ALLOY_CSP_NONCE__") {
			t.Errorf("permalink page kept the default head or the nonce placeholder:\n%s", html)
		}
		var embed struct {
			Title        string `json:"title"`
			ProviderName string `json:"provider_name"`
			ProviderURL  string `json:"provider_url"`
		}
		spectest.Check(t, anon.Get("/api/v1/oembed?url="+url.QueryEscape(e2ePublicURL+permalink)).Expect(t, 200), "getOEmbed").JSON(t, &embed)
		if embed.Title != "Ace clutch round" || embed.ProviderName != "alice on alloy" || embed.ProviderURL != e2ePublicURL+"/u/alice" {
			t.Errorf("oEmbed: %+v", embed)
		}
	})

	step("the webhook announced the clip", func(t *testing.T) {
		var published []delivery
		eventually(t, 30*time.Second, "a retried clip.published delivery", func() (bool, string) {
			published = hook.byEvent("clip.published")
			return len(published) >= 2, fmt.Sprintf("%d deliveries", len(hook.deliveries()))
		})
		if len(published) != 2 {
			t.Fatalf("%d clip.published deliveries, want the failed one and its retry", len(published))
		}
		if a, b := published[0].Header.Get("X-Alloy-Delivery"), published[1].Header.Get("X-Alloy-Delivery"); a == "" || a != b ||
			!bytes.Equal(published[0].Body, published[1].Body) {
			t.Errorf("the retry is not the same delivery: %q %q", a, b)
		}
		var hooks struct {
			Items []struct {
				LastDeliveryStatus  *int    `json:"lastDeliveryStatus"`
				LastDeliveryError   *string `json:"lastDeliveryError"`
				ConsecutiveFailures int     `json:"consecutiveFailures"`
			} `json:"items"`
		}
		eventually(t, 10*time.Second, "the webhook to record the successful retry", func() (bool, string) {
			spectest.Check(t, admin.c.Get("/api/v1/admin/webhooks").Expect(t, 200), "listAdminWebhooks").JSON(t, &hooks)
			h := hooks.Items[0]
			return h.LastDeliveryStatus != nil && *h.LastDeliveryStatus == 204 && h.ConsecutiveFailures == 0 && h.LastDeliveryError == nil,
				fmt.Sprintf("%+v", h)
		})
		d := published[1]
		if got, want := d.Header.Get("X-Alloy-Signature"), signatureOf(hookSecret, d.Body); got != want {
			t.Errorf("signature %q, want %q", got, want)
		}
		if ct := d.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("content type %q", ct)
		}
		var payload struct {
			Event      string `json:"event"`
			DeliveryID string `json:"deliveryId"`
			Clip       struct {
				ID           string  `json:"id"`
				URL          string  `json:"url"`
				Title        string  `json:"title"`
				Game         string  `json:"game"`
				ThumbnailURL *string `json:"thumbnailUrl"`
				VideoURL     *string `json:"videoUrl"`
				PublishedAt  *string `json:"publishedAt"`
			} `json:"clip"`
			Author struct {
				ID       string `json:"id"`
				Username string `json:"username"`
				URL      string `json:"url"`
			} `json:"author"`
		}
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			t.Fatalf("payload %s: %v", d.Body, err)
		}
		var parts struct {
			Clip   json.RawMessage `json:"clip"`
			Author json.RawMessage `json:"author"`
		}
		json.Unmarshal(d.Body, &parts) //nolint:errcheck
		requireKeys(t, "WebhookClipPublishedPayload", d.Body, "event", "deliveryId", "timestamp", "clip", "author")
		requireKeys(t, "WebhookClipPublishedPayload.clip", parts.Clip, "id", "url", "title", "description", "game",
			"durationMs", "thumbnailUrl", "videoUrl", "createdAt", "publishedAt")
		requireKeys(t, "WebhookClipPublishedPayload.author", parts.Author, "id", "username", "displayName", "url")
		og, _ := clip.rendition("144p10")
		switch {
		case payload.Event != "clip.published" || payload.DeliveryID != d.Header.Get("X-Alloy-Delivery"):
			t.Errorf("envelope: %s (delivery header %q)", d.Body, d.Header.Get("X-Alloy-Delivery"))
		case payload.Clip.ID != clip.ID || payload.Clip.Title != "Ace clutch round" || payload.Clip.Game != "E2E Quest":
			t.Errorf("clip: %s", d.Body)
		case payload.Clip.URL != e2ePublicURL+"/games/"+gameSlug+"/clips/"+clip.ID:
			t.Errorf("clip url %q", payload.Clip.URL)
		case payload.Clip.VideoURL == nil || *payload.Clip.VideoURL != e2ePublicURL+"/api/v1/clips/"+clip.ID+"/media/renditions/144p10?v="+og.Version:
			t.Errorf("video url %v", payload.Clip.VideoURL)
		case payload.Clip.ThumbnailURL == nil || *payload.Clip.ThumbnailURL != e2ePublicURL+"/api/v1/clips/"+clip.ID+"/media/thumbnail?v="+*clip.ThumbVersion:
			t.Errorf("thumbnail url %v", payload.Clip.ThumbnailURL)
		case payload.Clip.PublishedAt == nil || clip.PublishedAt == nil:
			t.Errorf("publishedAt %v", payload.Clip.PublishedAt)
		case payload.Author.ID != alice.id || payload.Author.Username != "alice" || payload.Author.URL != e2ePublicURL+"/u/alice":
			t.Errorf("author: %s", d.Body)
		}
	})

	var shotClip clipBody
	step("upload a screenshot", func(t *testing.T) {
		shotClip = uploadClip(t, alice.c, shot, "image/png", map[string]any{"title": "Victory screen", "width": 96, "height": 64})
		shotClip = waitSettled(t, alice.c, shotClip.ID)
		if shotClip.MediaKind != "image" || shotClip.PlaybackContentType != "image/png" || shotClip.ThumbVersion == nil {
			t.Fatalf("screenshot: %+v", shotClip)
		}
		src := fetch(t, x.browser(), "/api/v1/clips/"+shotClip.ID+"/media/source", "getClipSource", 200)
		if src.Header.Get("Content-Type") != "image/png" || !bytes.Equal(src.Body, shot) {
			t.Fatalf("screenshot source: %v, %d bytes", src.Header, len(src.Body))
		}
		fetch(t, x.browser(), "/api/v1/clips/"+shotClip.ID+"/media/thumbnail", "getClipThumbnail", 200)
		if ids := listIDs(t, x.browser(), "/api/v1/feed?media=image", "listFeed"); !contains(ids, shotClip.ID) || contains(ids, clip.ID) {
			t.Errorf("image feed: %v", ids)
		}
		if ids := listIDs(t, x.browser(), "/api/v1/feed", "listFeed"); contains(ids, shotClip.ID) {
			t.Errorf("video feed lists the screenshot: %v", ids)
		}
	})

	step("a multi-part upload is joined in part order", func(t *testing.T) {
		// Parts are fixed at 32 MiB, so a two-part upload needs a source
		// past that: the test video padded with a free atom, which players
		// and ffprobe skip.
		const size = 32<<20 + 64<<10
		padded := make([]byte, size)
		n := copy(padded, video)
		pad := size - n
		padded[n], padded[n+1], padded[n+2], padded[n+3] = byte(pad>>24), byte(pad>>16), byte(pad>>8), byte(pad)
		copy(padded[n+4:], "free")

		var created struct {
			ClipID string `json:"clipId"`
			Ticket struct {
				ChunkSizeBytes int `json:"chunkSizeBytes"`
			} `json:"ticket"`
		}
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "video/mp4", "sizeBytes": size, "title": "Two parts", "privacy": "unlisted",
		}).Expect(t, 201), "createClip").JSON(t, &created)
		chunk := created.Ticket.ChunkSizeBytes
		if chunk >= size {
			t.Fatalf("chunk size %d does not split a %d-byte upload", chunk, size)
		}
		part := func(n int) []byte { return padded[(n-1)*chunk : min(n*chunk, size)] }
		// The last part first, and a short first part that is retried.
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/2", part(2)).Expect(t, 204), "uploadClipPart")
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/1", part(1)[:1000]).Expect(t, 400), "uploadClipPart")
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+created.ClipID+"/upload/complete", nil).Expect(t, 400), "completeClipUpload")
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/1", part(1)).Expect(t, 204), "uploadClipPart")
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/3", []byte{1}).Expect(t, 400), "uploadClipPart")
		// Parts belong to the uploader.
		spectest.Check(t, bob.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/1", part(1)).Expect(t, 404), "uploadClipPart")
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+created.ClipID+"/upload/complete", nil).Expect(t, 204), "completeClipUpload")
		var finalized clipBody
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+created.ClipID+"/finalize", nil).Expect(t, 200), "finalizeClip").JSON(t, &finalized)
		if finalized.SourceSizeBytes == nil || *finalized.SourceSizeBytes != size {
			t.Fatalf("joined source size %v, want %d", deref(finalized.SourceSizeBytes), size)
		}
		// A join out of order would put padding where the MP4 header
		// belongs and fail processing. (Processing then remuxes the source
		// to faststart, which drops the padding.)
		two := waitSettled(t, alice.c, created.ClipID)
		if two.DurationMs == nil || *two.DurationMs < 2800 || len(two.Renditions) != 2 {
			t.Fatalf("two-part clip after processing: %s duration %v", two.state(), deref(two.DurationMs))
		}
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+two.ID, nil).Expect(t, 204), "deleteClip")
	})

	var bobShot clipBody
	step("a second user uploads a screenshot", func(t *testing.T) {
		bobShot = uploadClip(t, bob.c, shot, "image/png", map[string]any{"title": "Bob's screenshot", "mentionedUserIds": []string{alice.id}})
		bobShot = waitSettled(t, bob.c, bobShot.ID)
		if ids := listIDs(t, x.browser(), "/api/v1/users/alice/clips?tab=tagged", "listUserClips"); !contains(ids, bobShot.ID) {
			t.Errorf("tagged tab of the mentioned user: %v", ids)
		}
		// Another user's upload is not in alice's queue.
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+bobShot.ID+"/queue-dismissal", nil).Expect(t, 404), "dismissClipFromQueue")
	})

	step("a broken upload fails processing and can be deleted", func(t *testing.T) {
		// A real MP4 header (the ftyp box) over garbage passes the upload
		// checks and fails in the media pipeline.
		broken := append([]byte{}, video[:32]...)
		for i := 0; i < 4096; i++ {
			broken = append(broken, byte(i*31))
		}
		failed := uploadClip(t, alice.c, broken, "video/mp4", map[string]any{"title": "Broken"})
		eventually(t, transcodeTimeout, "the broken clip to fail", func() (bool, string) {
			failed = getClip(t, alice.c, failed.ID)
			// A failed attempt is retried after 30 s × attempt, up to three
			// attempts. Pull each retry forward.
			if failed.Status == "processing" && failed.FailureReason != nil {
				if _, err := x.app.DB.Exec(context.Background(),
					`update clip set encode_run_after = now() where id = $1 and encode_run_after > now()`, failed.ID); err != nil {
					t.Fatal(err)
				}
				x.app.Queue.Wake()
			}
			return failed.Status == "failed" && !failed.EncodeActive, failed.state()
		})
		if failed.FailureReason == nil || *failed.FailureReason == "" {
			t.Errorf("failed clip without a reason: %s", failed.state())
		}
		queue.waitFor(t, 10*time.Second, "the failed upsert", clipEvent(t, failed.ID, func(q queueEvent) bool {
			return q.Type == "upsert" && q.Clip.Status == "failed"
		}))
		spectest.Check(t, bob.c.Get("/api/v1/clips/"+failed.ID).Expect(t, 404), "getClip")
		fetch(t, alice.c, "/api/v1/clips/"+failed.ID+"/media/source", "getClipSource", 404)
		if ids := listIDs(t, alice.c, "/api/v1/users/alice/clips", "listUserClips"); !contains(ids, failed.ID) {
			t.Errorf("owner's profile hides their failed clip")
		}
		if ids := listIDs(t, x.browser(), "/api/v1/feed", "listFeed"); contains(ids, failed.ID) {
			t.Errorf("feed lists a failed clip")
		}
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+failed.ID, nil).Expect(t, 204), "deleteClip")
		eventually(t, 30*time.Second, "the failed clip's files to be deleted", func() (bool, string) {
			files := x.clipFiles(failed.ID)
			return len(files) == 0, fmt.Sprint(files)
		})
		if n := x.count(t, `select count(*) from webhook_delivery where clip_id = $1`, failed.ID); n != 0 {
			t.Errorf("a failed clip was announced")
		}
	})

	step("an abandoned upload expires", func(t *testing.T) {
		var created struct {
			ClipID string `json:"clipId"`
		}
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "image/png", "sizeBytes": len(shot), "title": "Abandoned",
		}).Expect(t, 201), "createClip").JSON(t, &created)
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+created.ClipID+"/upload/parts/1", shot).Expect(t, 204), "uploadClipPart")
		if files := x.clipFiles(created.ClipID); len(files) == 0 {
			t.Fatalf("no staged part on disk")
		}
		// Waiting out the shortest ticket (60 s) is too slow for a test;
		// move the deadline instead and wake the worker.
		if _, err := x.app.DB.Exec(context.Background(),
			`update clip set upload_cleanup_at = now() - interval '1 second' where id = $1`, created.ClipID); err != nil {
			t.Fatal(err)
		}
		if _, err := x.app.DB.Exec(context.Background(),
			`update upload_ticket set expires_at = now() - interval '1 second' where target_id = $1`, created.ClipID); err != nil {
			t.Fatal(err)
		}
		x.app.Uploads.WakeExpiry()
		queue.waitFor(t, 30*time.Second, "the expired upload's remove event", clipEvent(t, created.ClipID, func(q queueEvent) bool { return q.Type == "remove" }))
		spectest.Check(t, alice.c.Get("/api/v1/clips/"+created.ClipID).Expect(t, 404), "getClip")
		eventually(t, 30*time.Second, "the staged part to be deleted", func() (bool, string) {
			files := x.clipFiles(created.ClipID)
			return len(files) == 0, fmt.Sprint(files)
		})
	})

	step("another user views the clip", func(t *testing.T) {
		before := getClip(t, bob.c, clip.ID).ViewCount
		spectest.Check(t, bob.c.Do("POST", "/api/v1/clips/"+clip.ID+"/views", nil).Expect(t, 204), "recordClipView")
		spectest.Check(t, bob.c.Do("POST", "/api/v1/clips/"+clip.ID+"/views", nil).Expect(t, 204), "recordClipView")
		if got := getClip(t, bob.c, clip.ID).ViewCount; got != before+1 {
			t.Fatalf("view count after bob's views: %d, want %d", got, before+1)
		}

		anon := x.browser()
		res := spectest.Check(t, anon.Do("POST", "/api/v1/clips/"+clip.ID+"/views", nil).Expect(t, 204), "recordClipView")
		viewer := cookieOf(res, "alloy_viewer")
		if viewer == nil || viewer.MaxAge != 31536000 || !viewer.HttpOnly {
			t.Fatalf("viewer cookie: %+v", viewer)
		}
		res = spectest.Check(t, anon.Do("POST", "/api/v1/clips/"+clip.ID+"/views", nil).Expect(t, 204), "recordClipView")
		if cookieOf(res, "alloy_viewer") != nil {
			t.Errorf("viewer cookie re-issued to a viewer that has one")
		}
		if got := getClip(t, anon, clip.ID).ViewCount; got != before+2 {
			t.Fatalf("view count after the anonymous views: %d, want %d", got, before+2)
		}
		if ids := listIDs(t, anon, "/api/v1/feed?sort=top", "listFeed"); len(ids) == 0 || ids[0] != clip.ID {
			t.Errorf("top feed: %v", ids)
		}

		// Only the author edits.
		spectest.Check(t, bob.c.Do("PATCH", "/api/v1/clips/"+clip.ID, map[string]any{"title": "mine now"}).Expect(t, 403), "updateClip")
		spectest.Check(t, bob.c.Do("DELETE", "/api/v1/clips/"+clip.ID, nil).Expect(t, 403), "deleteClip")
		spectest.Check(t, bob.c.Do("POST", "/api/v1/clips/"+clip.ID+"/trim", map[string]any{"startMs": 0, "endMs": 1500}).Expect(t, 403), "trimClip")
		spectest.Check(t, anon.Do("PATCH", "/api/v1/clips/"+clip.ID, map[string]any{"title": "x"}).Expect(t, 401), "updateClip")
	})

	step("privacy changes decide who sees the clip", func(t *testing.T) {
		publishedAt := *getClip(t, alice.c, clip.ID).PublishedAt
		setPrivacy := func(privacy string) clipBody {
			var updated clipBody
			spectest.Check(t, alice.c.Do("PATCH", "/api/v1/clips/"+clip.ID,
				spectest.Request(t, "updateClip", map[string]any{"privacy": privacy})).Expect(t, 200), "updateClip").JSON(t, &updated)
			if updated.Privacy != privacy {
				t.Fatalf("privacy %q after setting %q", updated.Privacy, privacy)
			}
			return updated
		}
		anon := x.browser()
		media := []struct{ path, op string }{
			{"/media/source", "getClipSource"},
			{"/media/renditions/144p5", "getClipRendition"},
			{"/media/thumbnail", "getClipThumbnail"},
			{"/media/download", "downloadClip"},
		}

		setPrivacy("unlisted")
		getClip(t, bob.c, clip.ID)
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 200)
		if ids := listIDs(t, anon, "/api/v1/feed", "listFeed"); contains(ids, clip.ID) {
			t.Errorf("feed lists an unlisted clip")
		}

		setPrivacy("private")
		for _, viewer := range []*testutil.Client{bob.c, anon} {
			spectest.Check(t, viewer.Get("/api/v1/clips/"+clip.ID).Expect(t, 404), "getClip")
			for _, m := range media {
				fetch(t, viewer, "/api/v1/clips/"+clip.ID+m.path, m.op, 404)
			}
			spectest.Check(t, viewer.Do("POST", "/api/v1/clips/"+clip.ID+"/views", nil).Expect(t, 404), "recordClipView")
			if ids := listIDs(t, viewer, "/api/v1/users/alice/clips", "listUserClips"); contains(ids, clip.ID) {
				t.Errorf("profile shows a private clip to another viewer")
			}
			if ids := listIDs(t, viewer, "/api/v1/tags/e2e/clips", "listTagClips"); contains(ids, clip.ID) {
				t.Errorf("tag page shows a private clip")
			}
		}
		permalink := "/games/" + gameSlug + "/clips/" + clip.ID
		if page := anon.Get(permalink).Expect(t, 200); strings.Contains(string(page.Body), "Ace clutch round") {
			t.Errorf("permalink page of a private clip leaks its title")
		}
		spectest.Check(t, anon.Get("/api/v1/oembed?url="+url.QueryEscape(permalink)).Expect(t, 404), "getOEmbed")
		var found struct {
			Clips []json.RawMessage `json:"clips"`
		}
		spectest.Check(t, anon.Get("/api/v1/search?q=clutch").Expect(t, 200), "search").JSON(t, &found)
		if len(found.Clips) != 0 {
			t.Errorf("search finds a private clip")
		}
		var game struct {
			ClipCount int `json:"clipCount"`
		}
		spectest.Check(t, anon.Get("/api/v1/games/"+gameSlug).Expect(t, 200), "getGame").JSON(t, &game)
		if game.ClipCount != 0 {
			t.Errorf("game counts a private clip: %d", game.ClipCount)
		}
		// The owner and admins still see it, media included.
		for _, viewer := range []*testutil.Client{alice.c, admin.c} {
			getClip(t, viewer, clip.ID)
			for _, m := range media {
				res := fetch(t, viewer, "/api/v1/clips/"+clip.ID+m.path, m.op, 200)
				if cc := res.Header.Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
					t.Errorf("%s of a private clip: Cache-Control %q", m.path, cc)
				}
			}
		}
		if ids := listIDs(t, alice.c, "/api/v1/users/alice/clips", "listUserClips"); !contains(ids, clip.ID) {
			t.Errorf("owner's profile hides their private clip")
		}

		back := setPrivacy("public")
		if back.PublishedAt == nil || *back.PublishedAt != publishedAt {
			t.Errorf("publishedAt moved from %s to %v", publishedAt, back.PublishedAt)
		}
		getClip(t, bob.c, clip.ID)
		// Republishing does not announce the clip again.
		if n := x.count(t, `select count(*) from webhook_delivery where clip_id = $1`, clip.ID); n != 1 {
			t.Errorf("%d webhook deliveries for the clip after republishing", n)
		}
	})

	step("trimming re-runs the media pipeline", func(t *testing.T) {
		before := getClip(t, alice.c, clip.ID)
		old10, _ := before.rendition("144p10")
		var trimmed clipBody
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+clip.ID+"/trim",
			spectest.Request(t, "trimClip", map[string]any{"startMs": 500, "endMs": 2000})).Expect(t, 200), "trimClip").JSON(t, &trimmed)
		if trimmed.Status != "processing" || len(trimmed.Renditions) != 0 || trimmed.TrimStartMs == nil || *trimmed.TrimStartMs != 500 {
			t.Fatalf("trimmed clip: %+v", trimmed)
		}
		// While processing, the clip is the owner's alone again.
		spectest.Check(t, bob.c.Get("/api/v1/clips/"+clip.ID).Expect(t, 404), "getClip")

		queue.waitFor(t, transcodeTimeout, "the trimmed clip to settle on the stream", clipEvent(t, clip.ID, func(q queueEvent) bool {
			return q.Type == "upsert" && q.Clip.Status == "ready" && !q.Clip.EncodeActive
		}))
		after := waitSettled(t, alice.c, clip.ID)
		if after.TrimStartMs == nil || *after.TrimStartMs != 500 || after.TrimEndMs == nil || *after.TrimEndMs != 2000 {
			t.Fatalf("trim after processing: %v-%v", after.TrimStartMs, after.TrimEndMs)
		}
		if *after.SourceVersion == *before.SourceVersion {
			t.Errorf("playback version unchanged by the trim")
		}
		new10, ok := after.rendition("144p10")
		if !ok || len(after.Renditions) != 2 || new10.Version == old10.Version {
			t.Errorf("renditions after trim: %+v (before %+v)", after.Renditions, before.Renditions)
		}
		cut := fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 200)
		if cut.Header.Get("ETag") != `"src-`+*after.SourceVersion+`"` || bytes.Equal(cut.Body, sourceBytes) {
			t.Errorf("source after trim: ETag %q, %d bytes (before %d)", cut.Header.Get("ETag"), len(cut.Body), len(sourceBytes))
		}
		orig := fetch(t, alice.c, "/api/v1/clips/"+clip.ID+"/media/original", "getClipOriginal", 200)
		if int64(len(orig.Body)) != *before.SourceSizeBytes {
			t.Errorf("original changed by the trim: %d bytes, was %d", len(orig.Body), *before.SourceSizeBytes)
		}
		expectCode(t, spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+clip.ID+"/trim",
			map[string]any{"startMs": 500, "endMs": 2000}), "trimClip"), 400, "bad_request")
		clip = after
	})

	step("a new poster and an admin re-encode", func(t *testing.T) {
		var posted clipBody
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+clip.ID+"/poster",
			spectest.Request(t, "setClipPoster", map[string]any{"timeMs": 1500})).Expect(t, 200), "setClipPoster").JSON(t, &posted)
		if posted.ThumbVersion == nil || *posted.ThumbVersion == *clip.ThumbVersion {
			t.Fatalf("poster did not change the thumbnail version: %v", posted.ThumbVersion)
		}
		thumb := fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/thumbnail", "getClipThumbnail", 200)
		if thumb.Header.Get("ETag") != `"thumb1-`+*posted.ThumbVersion+`"` {
			t.Errorf("thumbnail ETag %q after the poster change", thumb.Header.Get("ETag"))
		}
		queue.waitFor(t, 10*time.Second, "the poster upsert", clipEvent(t, clip.ID, func(q queueEvent) bool {
			return q.Type == "upsert" && q.Clip.ThumbVersion != nil && *q.Clip.ThumbVersion == *posted.ThumbVersion
		}))

		// A clean ready clip is re-encoded by an admin only.
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+clip.ID+"/re-encode", nil).Expect(t, 403), "reEncodeClip")
		var queued clipBody
		spectest.Check(t, admin.c.Do("POST", "/api/v1/clips/"+clip.ID+"/re-encode", nil).Expect(t, 200), "reEncodeClip").JSON(t, &queued)
		if queued.Status != "ready" {
			t.Fatalf("re-encode took the clip out of ready: %s", queued.state())
		}
		// It keeps serving while it re-encodes.
		fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/renditions/144p10", "getClipRendition", 200)
		after := waitSettled(t, alice.c, clip.ID)
		if len(after.Renditions) != 2 || after.ThumbVersion == nil || *after.ThumbVersion != *posted.ThumbVersion {
			t.Errorf("after re-encode: renditions %+v, thumb %v (picked poster %s)", after.Renditions, after.ThumbVersion, *posted.ThumbVersion)
		}
		for _, r := range after.Renditions {
			fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/renditions/"+r.Name, "getClipRendition", 200)
		}
		clip = after
	})

	step("a new encoding ladder re-encodes existing clips", func(t *testing.T) {
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/config/transcoding", spectest.Request(t, "updateAdminTranscodingConfig", map[string]any{
			"tiers": []map[string]any{{"height": 144, "maxFps": 10, "maxrateKbps": 250, "og": true}},
		})).Expect(t, 200), "updateAdminTranscodingConfig")
		var after clipBody
		eventually(t, transcodeTimeout, "the clip to move to the new ladder", func() (bool, string) {
			after = getClip(t, alice.c, clip.ID)
			if after.Status != "ready" {
				t.Fatalf("clip left ready during a background re-encode: %s", after.state())
			}
			return len(after.Renditions) == 1 && !after.EncodeActive, after.state()
		})
		r := after.Renditions[0]
		if r.Name != "144p" || r.Fps != 10 {
			t.Errorf("rendition on the new ladder: %+v", r)
		}
		fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/renditions/"+r.Name, "getClipRendition", 200)
		fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/renditions/144p5", "getClipRendition", 404)
		if n := x.count(t, `select count(*) from webhook_delivery where clip_id = $1`, clip.ID); n != 1 {
			t.Errorf("%d webhook deliveries after the re-encode", n)
		}
		clip = after
	})

	step("moving a clip between games updates the game listings", func(t *testing.T) {
		const uncategorised = "00000000-0000-4000-8000-000000000000"
		anon := x.browser()
		var game struct {
			ClipCount int `json:"clipCount"`
		}
		spectest.Check(t, alice.c.Do("PATCH", "/api/v1/clips/"+clip.ID, map[string]any{"gameId": nil}).Expect(t, 200), "updateClip")
		spectest.Check(t, anon.Get("/api/v1/games/"+gameSlug).Expect(t, 200), "getGame").JSON(t, &game)
		if game.ClipCount != 0 {
			t.Errorf("game still counts a detached clip: %d", game.ClipCount)
		}
		if ids := listIDs(t, anon, "/api/v1/games", "listGames"); len(ids) != 1 || ids[0] != uncategorised {
			t.Errorf("games directory after detaching: %v", ids)
		}
		if ids := listIDs(t, anon, "/api/v1/feed?filter=game&gameId="+uncategorised, "listFeed"); !contains(ids, clip.ID) {
			t.Errorf("uncategorised feed: %v", ids)
		}
		spectest.Check(t, alice.c.Do("PATCH", "/api/v1/clips/"+clip.ID, map[string]any{"gameId": gameID}).Expect(t, 200), "updateClip")
		spectest.Check(t, anon.Get("/api/v1/games/"+gameSlug).Expect(t, 200), "getGame").JSON(t, &game)
		if game.ClipCount != 1 {
			t.Errorf("game count after reattaching: %d", game.ClipCount)
		}
		if ids := listIDs(t, anon, "/api/v1/games", "listGames"); len(ids) != 1 || ids[0] != gameID {
			t.Errorf("games directory after reattaching: %v", ids)
		}
	})

	step("the browse gate follows the admin setting", func(t *testing.T) {
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/config/auth",
			map[string]any{"requireAuthToBrowse": true}).Expect(t, 200), "updateAdminAuthConfig")
		anon := x.browser()
		spectest.Check(t, anon.Get("/api/v1/feed").Expect(t, 401), "listFeed")
		spectest.Check(t, anon.Get("/api/v1/users/alice/clips").Expect(t, 401), "listUserClips")
		spectest.Check(t, anon.Get("/api/v1/clips/"+clip.ID+"/media/download").Expect(t, 401), "downloadClip")
		// Shared links keep working.
		getClip(t, anon, clip.ID)
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 200)
		fetch(t, anon, "/api/v1/clips/"+clip.ID+"/media/thumbnail", "getClipThumbnail", 200)
		listIDs(t, bob.c, "/api/v1/feed", "listFeed")
		if res := anon.Get("/").Expect(t, 302); res.Header.Get("Location") != "/login" {
			t.Errorf("gated shell redirects to %q", res.Header.Get("Location"))
		}
		anon.Get("/login").Expect(t, 200)
		bob.c.Get("/").Expect(t, 200)
		if page := anon.Get("/games/x/clips/"+clip.ID).Expect(t, 200); !strings.Contains(string(page.Body), "og:title") {
			t.Errorf("gated permalink lost its preview")
		}
		var public struct {
			RequireAuthToBrowse bool `json:"requireAuthToBrowse"`
		}
		spectest.Check(t, anon.Get("/api/v1/instance/auth").Expect(t, 200), "getPublicAuthConfig").JSON(t, &public)
		if !public.RequireAuthToBrowse {
			t.Errorf("public auth config does not show the gate")
		}
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/config/auth",
			map[string]any{"requireAuthToBrowse": false}).Expect(t, 200), "updateAdminAuthConfig")
		listIDs(t, anon, "/api/v1/feed", "listFeed")
	})

	step("deleting a clip removes its rows and files", func(t *testing.T) {
		if files := x.clipFiles(shotClip.ID); len(files) == 0 {
			t.Fatalf("screenshot has no stored files before deletion")
		}
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+shotClip.ID, nil).Expect(t, 204), "deleteClip")
		spectest.Check(t, alice.c.Get("/api/v1/clips/"+shotClip.ID).Expect(t, 404), "getClip")
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+shotClip.ID, nil).Expect(t, 404), "deleteClip")
		fetch(t, alice.c, "/api/v1/clips/"+shotClip.ID+"/media/source", "getClipSource", 404)
		queue.waitFor(t, 10*time.Second, "a remove event", clipEvent(t, shotClip.ID, func(q queueEvent) bool { return q.Type == "remove" }))
		for _, table := range []string{"clip where id", "clip_rendition where clip_id", "upload_ticket where target_id", "clip_tag where clip_id"} {
			if n := x.count(t, `select count(*) from `+table+` = $1`, shotClip.ID); n != 0 {
				t.Errorf("%d rows left in %s", n, table)
			}
		}
		eventually(t, 30*time.Second, "the screenshot's files to be deleted", func() (bool, string) {
			files := x.clipFiles(shotClip.ID)
			return len(files) == 0, fmt.Sprint(files)
		})
		if ids := listIDs(t, x.browser(), "/api/v1/feed?media=image", "listFeed"); contains(ids, shotClip.ID) {
			t.Errorf("feed lists a deleted clip")
		}
	})

	step("avatar and clip archive", func(t *testing.T) {
		var me struct {
			Image *string `json:"image"`
		}
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/me/avatar", shot, "Content-Type", "image/png").Expect(t, 200), "putMyAvatar").JSON(t, &me)
		if me.Image == nil {
			t.Fatalf("no avatar URL after upload")
		}
		u, err := url.Parse(*me.Image)
		if err != nil {
			t.Fatalf("avatar URL %q: %v", *me.Image, err)
		}
		img := fetch(t, x.browser(), u.RequestURI(), "getUserAsset", 200)
		if img.Header.Get("Content-Type") != "image/webp" {
			t.Errorf("avatar content type %q", img.Header.Get("Content-Type"))
		}
		if files := x.userFiles(alice.id); len(files) != 1 {
			t.Errorf("avatar files: %v", files)
		}
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/me/avatar", []byte("not an image"), "Content-Type", "image/png").Expect(t, 400), "putMyAvatar")

		res := spectest.Check(t, alice.c.Get("/api/v1/me/clips/archive").Expect(t, 200), "downloadMyClipsArchive")
		zr, err := zip.NewReader(bytes.NewReader(res.Body), int64(len(res.Body)))
		if err != nil {
			t.Fatalf("archive: %v", err)
		}
		var names []string
		for _, f := range zr.File {
			names = append(names, f.Name)
			if f.Name == "001-Ace clutch round.mp4" && int64(f.UncompressedSize64) != *clip.SourceSizeBytes {
				t.Errorf("archived source is %d bytes, want %d", f.UncompressedSize64, *clip.SourceSizeBytes)
			}
		}
		if len(names) != 1 || names[0] != "001-Ace clutch round.mp4" {
			t.Errorf("archive entries: %v", names)
		}
	})

	step("admin limits apply to the next upload", func(t *testing.T) {
		var usage struct {
			UsedBytes  int64  `json:"usedBytes"`
			QuotaBytes *int64 `json:"quotaBytes"`
		}
		spectest.Check(t, alice.c.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage").JSON(t, &usage)
		if usage.UsedBytes != *clip.SourceSizeBytes || usage.QuotaBytes != nil {
			t.Fatalf("storage before limits: %+v (clip source %d)", usage, *clip.SourceSizeBytes)
		}

		// A smaller screenshot limit refuses the next screenshot.
		spectest.Check(t, admin.c.Do("PUT", "/api/v1/admin/config/upload-limits",
			spectest.Request(t, "replaceAdminUploadLimits", map[string]any{"screenshotMaxBytes": len(shot) - 1})).Expect(t, 200), "replaceAdminUploadLimits")
		res := spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "image/png", "sizeBytes": len(shot), "title": "too big",
		}), "createClip")
		expectCode(t, res, 400, "validation_failed")
		spectest.Check(t, admin.c.Do("PUT", "/api/v1/admin/config/upload-limits", map[string]any{}).Expect(t, 200), "replaceAdminUploadLimits")

		// A quota below usage + size refuses the next upload.
		quota := usage.UsedBytes + int64(len(shot)) - 1
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+alice.id,
			spectest.Request(t, "updateAdminUser", map[string]any{"storageQuotaBytes": quota})).Expect(t, 200), "updateAdminUser")
		res = expectCode(t, spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "image/png", "sizeBytes": len(shot), "title": "over quota",
		}), "createClip"), 413, "storage_quota_exceeded")
		var quotaErr struct {
			Error struct {
				Details struct {
					UsedBytes  int64 `json:"usedBytes"`
					QuotaBytes int64 `json:"quotaBytes"`
				} `json:"details"`
			} `json:"error"`
		}
		res.JSON(t, &quotaErr)
		if quotaErr.Error.Details.UsedBytes != usage.UsedBytes || quotaErr.Error.Details.QuotaBytes != quota {
			t.Errorf("quota details: %s", res.Body)
		}
		spectest.Check(t, alice.c.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage").JSON(t, &usage)
		if usage.QuotaBytes == nil || *usage.QuotaBytes != quota {
			t.Errorf("storage quota: %v, want %d", usage.QuotaBytes, quota)
		}
		// Finalize checks again, catching a quota lowered mid-upload.
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+alice.id,
			map[string]any{"storageQuotaBytes": nil}).Expect(t, 200), "updateAdminUser")
		var pending struct {
			ClipID string `json:"clipId"`
		}
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "image/png", "sizeBytes": len(shot), "title": "squeezed",
		}).Expect(t, 201), "createClip").JSON(t, &pending)
		spectest.Check(t, alice.c.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage").JSON(t, &usage)
		if usage.UsedBytes != *clip.SourceSizeBytes+int64(len(shot)) {
			t.Errorf("usage with a pending upload: %d, want %d", usage.UsedBytes, *clip.SourceSizeBytes+int64(len(shot)))
		}
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+pending.ClipID+"/upload/parts/1", shot).Expect(t, 204), "uploadClipPart")
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+pending.ClipID+"/upload/complete", nil).Expect(t, 204), "completeClipUpload")
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+alice.id,
			map[string]any{"storageQuotaBytes": quota}).Expect(t, 200), "updateAdminUser")
		expectCode(t, spectest.Check(t, alice.c.Do("POST", "/api/v1/clips/"+pending.ClipID+"/finalize", nil), "finalizeClip"), 413, "storage_quota_exceeded")
		if squeezed := getClip(t, alice.c, pending.ClipID); squeezed.Status != "failed" {
			t.Errorf("clip refused at finalize: %s", squeezed.state())
		}
		spectest.Check(t, alice.c.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage").JSON(t, &usage)
		if usage.UsedBytes != *clip.SourceSizeBytes {
			t.Errorf("usage after the refused finalize: %d, want %d", usage.UsedBytes, *clip.SourceSizeBytes)
		}
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+pending.ClipID, nil).Expect(t, 204), "deleteClip")

		// One byte more fits exactly.
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+alice.id,
			map[string]any{"storageQuotaBytes": quota + 1}).Expect(t, 200), "updateAdminUser")
		fits := uploadClip(t, alice.c, shot, "image/png", map[string]any{"title": "fits"})
		waitSettled(t, alice.c, fits.ID)
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/clips/"+fits.ID, nil).Expect(t, 204), "deleteClip")
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+alice.id,
			map[string]any{"storageQuotaBytes": nil}).Expect(t, 200), "updateAdminUser")

		// The default quota applies to accounts created afterwards.
		spectest.Check(t, admin.c.Do("PUT", "/api/v1/admin/config/limits",
			spectest.Request(t, "replaceAdminLimits", map[string]any{"defaultStorageQuotaBytes": 123456})).Expect(t, 200), "replaceAdminLimits")
		dave := x.signUp(t, "dave")
		daveAuth = dave.auth
		spectest.Check(t, dave.c.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage").JSON(t, &usage)
		if usage.QuotaBytes == nil || *usage.QuotaBytes != 123456 || usage.UsedBytes != 0 {
			t.Errorf("new account storage: %+v", usage)
		}
		spectest.Check(t, admin.c.Do("PUT", "/api/v1/admin/config/limits", map[string]any{}).Expect(t, 200), "replaceAdminLimits")
	})

	step("passkeys can be added and removed, never the last one", func(t *testing.T) {
		var list struct {
			Items []struct {
				ID   string  `json:"id"`
				Name *string `json:"name"`
			} `json:"items"`
		}
		spectest.Check(t, alice.c.Get("/api/v1/me/passkeys").Expect(t, 200), "listMyPasskeys").JSON(t, &list)
		if len(list.Items) != 1 {
			t.Fatalf("passkeys: %+v", list.Items)
		}
		first := list.Items[0].ID
		expectCode(t, spectest.Check(t, alice.c.Do("DELETE", "/api/v1/me/passkeys/"+first, nil), "deleteMyPasskey"), 400, "last_sign_in_method")

		second := newAuthenticator(t)
		opts := ceremonyOf(t, spectest.Check(t, alice.c.Do("POST", "/api/v1/me/passkeys/options", nil).Expect(t, 200), "startMyPasskeyRegistration"))
		body := second.register(opts)
		body["name"] = "laptop"
		spectest.Check(t, alice.c.Do("POST", "/api/v1/me/passkeys", spectest.Request(t, "createMyPasskey", body)).Expect(t, 201), "createMyPasskey")
		spectest.Check(t, alice.c.Get("/api/v1/me/passkeys").Expect(t, 200), "listMyPasskeys").JSON(t, &list)
		if len(list.Items) != 2 {
			t.Fatalf("passkeys after adding: %+v", list.Items)
		}
		spectest.Check(t, alice.c.Do("DELETE", "/api/v1/me/passkeys/"+first, nil).Expect(t, 204), "deleteMyPasskey")

		// The removed passkey no longer signs in; the new one does.
		_, res := x.signIn(t, alice.auth)
		if res.StatusCode != 400 {
			t.Fatalf("sign-in with a removed passkey: %d %s", res.StatusCode, res.Body)
		}
		b, res := x.signIn(t, second)
		res.Expect(t, 200)
		alice.c, alice.auth = b, second
	})

	step("a recovery key signs in with a new passkey and ends old sessions", func(t *testing.T) {
		var key struct {
			RecoveryKey string `json:"recoveryKey"`
		}
		spectest.Check(t, alice.c.Do("POST", "/api/v1/me/recovery-key", nil).Expect(t, 200), "rotateMyRecoveryKey").JSON(t, &key)
		var status struct {
			CreatedAt *string `json:"createdAt"`
		}
		spectest.Check(t, alice.c.Get("/api/v1/me/recovery-key").Expect(t, 200), "getMyRecoveryKey").JSON(t, &status)
		if status.CreatedAt == nil {
			t.Fatalf("recovery key status: %+v", status)
		}
		oldSession := alice.c

		b := x.browser()
		typed := strings.ToLower(strings.ReplaceAll(key.RecoveryKey, "-", " "))
		opts := ceremonyOf(t, spectest.Check(t, b.Do("POST", "/api/v1/auth/recovery/options",
			spectest.Request(t, "startAccountRecovery", map[string]any{"username": " ALICE ", "recoveryKey": typed})).Expect(t, 200), "startAccountRecovery"))
		third := newAuthenticator(t)
		res := spectest.Check(t, b.Do("POST", "/api/v1/auth/recovery/verify", third.register(opts)).Expect(t, 200), "finishAccountRecovery")
		var recovered struct {
			Session     sessionBody `json:"session"`
			RecoveryKey struct {
				RecoveryKey string `json:"recoveryKey"`
			} `json:"recoveryKey"`
		}
		res.JSON(t, &recovered)
		if recovered.Session.User.ID != alice.id || recovered.RecoveryKey.RecoveryKey == "" || recovered.RecoveryKey.RecoveryKey == key.RecoveryKey {
			t.Fatalf("recovery: %s", res.Body)
		}
		if who := x.whoami(t, oldSession); who != nil {
			t.Errorf("session from before the recovery survived")
		}
		spectest.Check(t, oldSession.Get("/api/v1/me/storage").Expect(t, 401), "getMyStorage")
		// The used key is gone.
		spectest.Check(t, x.browser().Do("POST", "/api/v1/auth/recovery/options",
			map[string]any{"username": "alice", "recoveryKey": key.RecoveryKey}).Expect(t, 400), "startAccountRecovery")
		alice.c, alice.auth = b, third
		_, res = x.signIn(t, third)
		res.Expect(t, 200)
	})

	step("an admin suspension ends the user's sessions", func(t *testing.T) {
		getClip(t, bob.c, clip.ID)
		var updated struct {
			Status string `json:"status"`
		}
		spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+bob.id,
			map[string]any{"status": "disabled"}).Expect(t, 200), "updateAdminUser").JSON(t, &updated)
		if updated.Status != "disabled" {
			t.Fatalf("status after suspension: %q", updated.Status)
		}
		if who := x.whoami(t, bob.c); who != nil {
			t.Errorf("suspended user's session survived: %+v", who)
		}
		spectest.Check(t, bob.c.Get("/api/v1/me/storage").Expect(t, 401), "getMyStorage")
		_, res := x.signIn(t, bob.auth)
		expectCode(t, res, 403, "account_banned")
		// A suspended author's clips are hidden from everyone but admins.
		spectest.Check(t, x.browser().Get("/api/v1/clips/"+bobShot.ID).Expect(t, 404), "getClip")
		fetch(t, alice.c, "/api/v1/clips/"+bobShot.ID+"/media/source", "getClipSource", 404)
		if ids := listIDs(t, x.browser(), "/api/v1/feed?media=image", "listFeed"); contains(ids, bobShot.ID) {
			t.Errorf("feed lists a suspended author's clip")
		}
		getClip(t, admin.c, bobShot.ID)
		// The admin cannot suspend themselves out of the last admin seat.
		expectCode(t, spectest.Check(t, admin.c.Do("PATCH", "/api/v1/admin/users/"+admin.id,
			map[string]any{"status": "disabled"}), "updateAdminUser"), 400, "last_admin_sign_in")
	})

	step("an admin deletes a user with their clips", func(t *testing.T) {
		if files := x.clipFiles(bobShot.ID); len(files) == 0 {
			t.Fatalf("bob's screenshot has no files")
		}
		views := getClip(t, alice.c, clip.ID).ViewCount
		spectest.Check(t, admin.c.Do("DELETE", "/api/v1/admin/users/"+bob.id, nil).Expect(t, 204), "deleteAdminUser")
		// Bob's view of alice's clip outlives him, detached.
		if got := getClip(t, alice.c, clip.ID).ViewCount; got != views {
			t.Errorf("view count changed from %d to %d when the viewer was deleted", views, got)
		}
		if n := x.count(t, `select count(*) from clip_view where clip_id = $1 and user_id is null`, clip.ID); n < 2 {
			t.Errorf("%d anonymous views of the clip after deleting a viewer, want bob's and the anonymous one", n)
		}
		spectest.Check(t, admin.c.Do("DELETE", "/api/v1/admin/users/"+bob.id, nil).Expect(t, 404), "deleteAdminUser")
		spectest.Check(t, admin.c.Get("/api/v1/clips/"+bobShot.ID).Expect(t, 404), "getClip")
		if n := x.count(t, `select count(*) from "user" where id = $1`, bob.id); n != 0 {
			t.Errorf("deleted user row survived")
		}
		eventually(t, 30*time.Second, "bob's files to be deleted", func() (bool, string) {
			files := x.clipFiles(bobShot.ID)
			return len(files) == 0, fmt.Sprint(files)
		})
	})

	step("a self-disabled account reactivates at sign-in", func(t *testing.T) {
		dave, _ := x.signIn(t, daveAuth)
		var disabled struct {
			DisabledAt string `json:"disabledAt"`
		}
		res := spectest.Check(t, dave.Do("POST", "/api/v1/me/disable", nil).Expect(t, 200), "disableMe")
		res.JSON(t, &disabled)
		if disabled.DisabledAt == "" {
			t.Fatalf("disable: %s", res.Body)
		}
		if who := x.whoami(t, dave); who != nil {
			t.Fatalf("session survived disabling the account")
		}
		b, res := x.signIn(t, daveAuth)
		expectCode(t, res, 409, "account_reactivation_required")
		if c := cookieOf(res, "alloy_account_reactivation"); c == nil || c.Path != "/api/v1/auth/reactivate" || c.MaxAge != 600 {
			t.Fatalf("reactivation cookie: %+v", c)
		}
		spectest.Check(t, b.Do("POST", "/api/v1/auth/reactivate", nil).Expect(t, 200), "reactivateAccount")
		if who := x.whoami(t, b); who == nil || who.User.Status != "active" {
			t.Fatalf("session after reactivation: %+v", who)
		}
		spectest.Check(t, b.Do("POST", "/api/v1/auth/reactivate", nil).Expect(t, 400), "reactivateAccount")
	})

	step("deleting an account removes its clips and files", func(t *testing.T) {
		// Alice still owns the trimmed video, with renditions, a cut, a
		// waveform and a thumbnail on disk.
		if files := x.clipFiles(clip.ID); len(files) < 4 {
			t.Fatalf("video files before account deletion: %v", files)
		}
		// And an upload in progress.
		var pending struct {
			ClipID string `json:"clipId"`
		}
		spectest.Check(t, alice.c.Do("POST", "/api/v1/clips", map[string]any{
			"contentType": "video/mp4", "sizeBytes": len(video), "title": "half done",
		}).Expect(t, 201), "createClip").JSON(t, &pending)
		spectest.Check(t, alice.c.Do("PUT", "/api/v1/clips/"+pending.ClipID+"/upload/parts/1", video).Expect(t, 204), "uploadClipPart")

		res := spectest.Check(t, alice.c.Do("DELETE", "/api/v1/me", nil).Expect(t, 204), "deleteMe")
		if c := cookieOf(res, "alloy_session"); c == nil || c.MaxAge >= 0 {
			t.Errorf("account deletion did not clear the session cookie: %v", res.Header.Values("Set-Cookie"))
		}
		queue.waitFor(t, 10*time.Second, "a remove event for the video", clipEvent(t, clip.ID, func(q queueEvent) bool { return q.Type == "remove" }))
		spectest.Check(t, admin.c.Get("/api/v1/clips/"+clip.ID).Expect(t, 404), "getClip")
		spectest.Check(t, x.browser().Get("/api/v1/users/alice").Expect(t, 404), "getUserProfile")
		if n := x.count(t, `select count(*) from "user" where id = $1`, alice.id); n != 0 {
			t.Errorf("user row survived deletion")
		}
		if n := x.count(t, `select count(*) from clip where author_id = $1`, alice.id); n != 0 {
			t.Errorf("%d clips survived the account", n)
		}
		eventually(t, 30*time.Second, "the video's files and the avatar to be deleted", func() (bool, string) {
			files := append(append(x.clipFiles(clip.ID), x.clipFiles(pending.ClipID)...), x.userFiles(alice.id)...)
			return len(files) == 0, fmt.Sprint(files)
		})
		_, res = x.signIn(t, alice.auth)
		if res.StatusCode != 400 {
			t.Errorf("deleted account signed in: %d %s", res.StatusCode, res.Body)
		}
		var game struct {
			ClipCount int `json:"clipCount"`
		}
		spectest.Check(t, x.browser().Get("/api/v1/games/"+gameSlug).Expect(t, 200), "getGame").JSON(t, &game)
		if game.ClipCount != 0 {
			t.Errorf("game still counts the deleted clip")
		}
	})
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// sessionCookieOf returns the session cookie in c's jar.
func sessionCookieOf(t *testing.T, c *testutil.Client) *http.Cookie {
	t.Helper()
	base, _ := url.Parse(c.BaseURL)
	for _, cookie := range c.HTTP.Jar.Cookies(base) {
		if cookie.Name == "alloy_session" {
			return &http.Cookie{Name: cookie.Name, Value: cookie.Value, Path: "/"}
		}
	}
	t.Fatalf("no session cookie in the jar")
	return nil
}
