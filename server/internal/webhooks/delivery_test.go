package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/testutil"
	"github.com/zekurio/alloy/server/internal/web/linkpreview"
)

// reannounceKey is a fresh ledger key, as an admin re-announce passes.
func reannounceKey(clipID string) string { return "clip.reannounce:" + clipID + ":" + httpx.NewUUID() }

func claim(t *testing.T, s *Service, clipID, key string) int {
	t.Helper()
	n, err := s.ClaimClipPublishedDeliveries(context.Background(), s.pool, clipID, key)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return n
}

func TestClaimIsIdempotentAndChecksEligibility(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	c := seedClip(t, pool, clipSeed{})

	if n := claim(t, s, c.ID, ""); n != 0 {
		t.Fatalf("claim without webhooks: %d, want 0", n)
	}
	active := insertWebhook(t, pool, ProviderGeneric, "http://127.0.0.1:1/a", "", true)
	paused := insertWebhook(t, pool, ProviderGeneric, "http://127.0.0.1:1/b", "", false)

	if n := claim(t, s, c.ID, ""); n != 2 {
		t.Fatalf("first claim: %d, want 2 (paused webhooks claim too)", n)
	}
	// A clip published twice (flipped private and public again) claims
	// nothing the second time.
	if n := claim(t, s, c.ID, ""); n != 0 {
		t.Fatalf("second claim: %d, want 0", n)
	}
	for _, id := range []string{active, paused} {
		d := onlyDelivery(t, pool, id)
		if d.Status != "pending" || d.Attempts != 0 {
			t.Fatalf("delivery %+v", d)
		}
	}
	// An admin re-announce uses a fresh key and queues again.
	if n := claim(t, s, c.ID, reannounceKey(c.ID)); n != 2 {
		t.Fatalf("reannounce claim: %d, want 2", n)
	}

	cases := map[string]clipSeed{
		"private":           {privacy: "private"},
		"unlisted":          {privacy: "unlisted"},
		"not ready":         {status: "processing"},
		"no og rendition":   {noOG: true},
		"announcements off": {announcementsOff: true},
		"author disabled":   {authorDisabled: true},
	}
	for name, seed := range cases {
		other := seedClip(t, pool, seed)
		if n := claim(t, s, other.ID, ""); n != 0 {
			t.Errorf("%s: claimed %d, want 0", name, n)
		}
	}
	if n := claim(t, s, "00000000-0000-4000-8000-00000000abcd", ""); n != 0 {
		t.Errorf("unknown clip: claimed %d", n)
	}
}

func TestGenericDeliveryIsSignedAndMatchesSpec(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	rc := newReceiver(t)
	clip := seedClip(t, pool, clipSeed{authorDisplayName: "Ann"})
	const secret = "s3cret"
	signed := insertWebhook(t, pool, ProviderGeneric, rc.URL+"/signed?x=1", secret, true)
	if n := claim(t, s, clip.ID, ""); n != 1 {
		t.Fatalf("claimed %d", n)
	}

	if res := runOnce(t, s); !res.Worked {
		t.Fatalf("runOnce: %+v", res)
	}
	req := rc.last(t)
	d := onlyDelivery(t, pool, signed)

	if req.Method != http.MethodPost || req.Path != "/signed" || req.Query["x"][0] != "1" {
		t.Fatalf("request %s %s %v", req.Method, req.Path, req.Query)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("content-type %q", got)
	}
	if got := req.Header.Get(EventHeader); got != EventClipPublished {
		t.Errorf("event header %q", got)
	}
	if got := req.Header.Get(DeliveryHeader); got != d.ID {
		t.Errorf("delivery header %q, want %s", got, d.ID)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(req.Body)
	if got, want := req.Header.Get(SignatureHeader), "sha256="+hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Errorf("signature %q, want %q", got, want)
	}
	checkSchema(t, "WebhookClipPublishedPayload", req.Body)

	var body ClipPublishedPayload
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	var thumbKey string
	if err := pool.QueryRow(context.Background(), `select thumb_key from clip where id = $1`, clip.ID).Scan(&thumbKey); err != nil {
		t.Fatal(err)
	}
	wantURL := testOrigin + "/games/" + clip.GameSlug + "/clips/" + clip.ID
	switch {
	case body.Event != EventClipPublished || body.DeliveryID != d.ID:
		t.Errorf("envelope %s %s", body.Event, body.DeliveryID)
	case time.Time(body.Timestamp).UnixMilli() != d.CreatedAt.UnixMilli():
		t.Errorf("timestamp %v, want delivery creation %v", time.Time(body.Timestamp), d.CreatedAt)
	case body.Clip.URL != wantURL:
		t.Errorf("clip url %s, want %s", body.Clip.URL, wantURL)
	case body.Clip.Game != "Deep Rock" || body.Clip.Title != "Triple kill" || *body.Clip.Description != "so clean":
		t.Errorf("clip %+v", body.Clip)
	case *body.Clip.DurationMs != 30500:
		t.Errorf("duration %v", *body.Clip.DurationMs)
	case *body.Clip.ThumbnailURL != testOrigin+"/api/v1/clips/"+clip.ID+"/media/thumbnail?v="+linkpreview.AssetVersion(thumbKey):
		t.Errorf("thumbnail %s", *body.Clip.ThumbnailURL)
	case *body.Clip.VideoURL != testOrigin+"/api/v1/clips/"+clip.ID+"/media/renditions/720p30?v="+linkpreview.AssetVersion("r/720.mp4"):
		t.Errorf("video %s", *body.Clip.VideoURL)
	case body.Clip.PublishedAt == nil || !time.Time(*body.Clip.PublishedAt).Equal(time.Date(2026, 2, 28, 10, 0, 0, 0, time.UTC)):
		t.Errorf("publishedAt %v", body.Clip.PublishedAt)
	case body.Author.ID != clip.AuthorID || body.Author.Username != clip.AuthorUsername ||
		body.Author.DisplayName == nil || *body.Author.DisplayName != "Ann" ||
		body.Author.URL != testOrigin+"/u/"+clip.AuthorUsername:
		t.Errorf("author %+v", body.Author)
	}

	if d.Status != "succeeded" || d.Attempts != 1 || d.DeliveredAt == nil || !d.DeliveredAt.Equal(c.Now()) ||
		*d.ResponseStatus != 204 || d.Error != nil || d.MessageID != nil {
		t.Errorf("delivery %+v", d)
	}
	st := stateOf(t, pool, signed)
	if !st.LastDeliveryAt.Equal(c.Now()) || *st.LastDeliveryStatus != 204 || st.LastDeliveryError != nil || st.ConsecutiveFailures != 0 {
		t.Errorf("webhook state %+v", st)
	}
	if res := runOnce(t, s); res.Worked || !res.NextRunAt.IsZero() {
		t.Errorf("idle runOnce: %+v", res)
	}
}

func TestUnsignedGenericAndUncategorisedClip(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	rc := newReceiver(t)
	clip := seedClip(t, pool, clipSeed{noGame: true, noThumb: true})
	insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")
	runOnce(t, s)

	req := rc.last(t)
	if _, ok := req.Header[http.CanonicalHeaderKey(SignatureHeader)]; ok {
		t.Errorf("unsigned delivery carries %s", SignatureHeader)
	}
	checkSchema(t, "WebhookClipPublishedPayload", req.Body)
	var body ClipPublishedPayload
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Clip.URL != testOrigin+"/games/uncategorised/clips/"+clip.ID || body.Clip.Game != "Uncategorised" ||
		body.Clip.ThumbnailURL != nil || body.Author.DisplayName != nil {
		t.Errorf("clip %+v author %+v", body.Clip, body.Author)
	}
	if !strings.Contains(string(req.Body), `"thumbnailUrl":null`) {
		t.Errorf("thumbnailUrl must be null, not absent: %s", req.Body)
	}
}

func TestMessageProviderPostsEditsAndReplaces(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	rc := newReceiver(t)
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderDiscord, rc.URL+"/api/webhooks/42/tok-en?thread_id=9", "ignored", true)

	rc.setRespond(respondStatus(200, `{"id":"1001","content":"x"}`))
	claim(t, s, clip.ID, "")
	runOnce(t, s)
	req := rc.last(t)
	if req.Method != http.MethodPost || req.Path != "/api/webhooks/42/tok-en" ||
		req.Query.Get("wait") != "true" || req.Query.Get("thread_id") != "9" {
		t.Fatalf("post %s %s %v", req.Method, req.Path, req.Query)
	}
	for _, h := range []string{EventHeader, DeliveryHeader, SignatureHeader} {
		if req.Header.Get(h) != "" {
			t.Errorf("message provider got %s", h)
		}
	}
	checkSchema(t, "WebhookMessagePayload", req.Body)
	var msg struct{ Content string }
	json.Unmarshal(req.Body, &msg) //nolint:errcheck
	if msg.Content != testOrigin+"/games/"+clip.GameSlug+"/clips/"+clip.ID {
		t.Errorf("content %q", msg.Content)
	}
	if d := onlyDelivery(t, pool, hook); d.Status != "succeeded" || d.MessageID == nil || *d.MessageID != "1001" {
		t.Fatalf("delivery %+v", d)
	}

	// A re-announce edits the recorded message, keeping only thread_id.
	rc.setRespond(respondStatus(200, `not json`))
	claim(t, s, clip.ID, reannounceKey(clip.ID))
	runOnce(t, s)
	req = rc.last(t)
	if req.Method != http.MethodPatch || req.Path != "/api/webhooks/42/tok-en/messages/1001" ||
		len(req.Query) != 1 || req.Query.Get("thread_id") != "9" {
		t.Fatalf("edit %s %s %v", req.Method, req.Path, req.Query)
	}
	rows := deliveries(t, pool, hook)
	// An edit whose response is unreadable still records the edited id.
	if d := rows[1]; d.Status != "succeeded" || d.MessageID == nil || *d.MessageID != "1001" {
		t.Fatalf("edit delivery %+v", d)
	}

	// Unknown Message falls back to a new post; any other 404 is a failure.
	rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			w.WriteHeader(404)
			io.WriteString(w, `{"code":10008,"message":"Unknown Message"}`) //nolint:errcheck
			return
		}
		io.WriteString(w, `{"id":"2002"}`) //nolint:errcheck
	})
	claim(t, s, clip.ID, reannounceKey(clip.ID))
	runOnce(t, s)
	all := rc.got()
	if n := len(all); all[n-2].Method != http.MethodPatch || all[n-1].Method != http.MethodPost ||
		all[n-1].Query.Get("wait") != "true" {
		t.Fatalf("fallback requests %s then %s", all[n-2].Method, all[n-1].Method)
	}
	if d := deliveries(t, pool, hook)[2]; d.MessageID == nil || *d.MessageID != "2002" {
		t.Fatalf("fallback delivery %+v", d)
	}

	rc.setRespond(respondStatus(404, `{"code":10015,"message":"Unknown Webhook"}`))
	claim(t, s, clip.ID, reannounceKey(clip.ID))
	before := len(rc.got())
	runOnce(t, s)
	if got := len(rc.got()) - before; got != 1 {
		t.Fatalf("unknown webhook made %d requests, want 1 (no repost)", got)
	}
	if d := deliveries(t, pool, hook)[3]; d.Status != "pending" || *d.ResponseStatus != 404 ||
		!strings.HasPrefix(*d.Error, `404: {"code":10015`) {
		t.Fatalf("404 delivery %+v", d)
	}
}

func TestOptOutStopsPendingRetry(t *testing.T) {
	pool := testutil.DB(t)
	clock := newClock()
	s := newTestService(t, pool, clock, 0)
	rc := newReceiver(t)
	rc.setRespond(respondStatus(500, "retry"))
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")
	runOnce(t, s)
	if _, err := pool.Exec(t.Context(), `update "user" set clip_announcements_enabled=false where id=(select author_id from clip where id=$1)`, clip.ID); err != nil {
		t.Fatal(err)
	}
	clock.Advance(30 * time.Second)
	runOnce(t, s)
	if d := onlyDelivery(t, pool, hook); d.Status != "failed" || d.Attempts != 1 || len(rc.got()) != 1 {
		t.Fatalf("retried after opt-out: %+v", d)
	}
}

func TestRetryScheduleAndGiveUp(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	rc := newReceiver(t)
	rc.setRespond(respondStatus(500, "boom"))
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")

	deliveryID := ""
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		if res := runOnce(t, s); !res.Worked {
			t.Fatalf("attempt %d did not run: %+v", attempt, res)
		}
		d := onlyDelivery(t, pool, hook)
		if deliveryID == "" {
			deliveryID = d.ID
		}
		if got := rc.last(t).Header.Get(DeliveryHeader); got != deliveryID {
			t.Fatalf("attempt %d delivery header %s, want stable %s", attempt, got, deliveryID)
		}
		st := stateOf(t, pool, hook)
		if d.Attempts != attempt || *d.ResponseStatus != 500 || *d.Error != "500: boom" ||
			st.ConsecutiveFailures != attempt || *st.LastDeliveryError != "500: boom" {
			t.Fatalf("attempt %d: delivery %+v state %+v", attempt, d, st)
		}
		if attempt < MaxAttempts {
			want := c.Now().Add(time.Duration(attempt) * 30 * time.Second)
			if d.Status != "pending" || !d.NextAttemptAt.Equal(want) {
				t.Fatalf("attempt %d: %s next %v, want pending at %v", attempt, d.Status, d.NextAttemptAt, want)
			}
			// Not due yet: the worker reports when it will be.
			if res := runOnce(t, s); res.Worked || !res.NextRunAt.Equal(want) {
				t.Fatalf("attempt %d early run: %+v", attempt, res)
			}
			c.Advance(time.Duration(attempt) * 30 * time.Second)
		} else if d.Status != "failed" {
			t.Fatalf("after %d attempts status %s, want failed", attempt, d.Status)
		}
	}
	if n := len(rc.got()); n != MaxAttempts {
		t.Fatalf("receiver got %d requests, want %d", n, MaxAttempts)
	}
	c.Advance(time.Hour)
	if res := runOnce(t, s); res.Worked || !res.NextRunAt.IsZero() {
		t.Fatalf("gave-up delivery still scheduled: %+v", res)
	}
	// The ledger row stays, so the clip is never claimed again for it.
	if n := claim(t, s, clip.ID, ""); n != 0 {
		t.Fatalf("re-claim after give-up: %d", n)
	}
}

func TestRetryAfterTimeoutThenSuccess(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 150*time.Millisecond)
	rc := newReceiver(t)
	rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")

	runOnce(t, s)
	d := onlyDelivery(t, pool, hook)
	if d.Status != "pending" || d.ResponseStatus != nil || !strings.Contains(*d.Error, "timed out") ||
		!d.NextAttemptAt.Equal(c.Now().Add(30*time.Second)) {
		t.Fatalf("after timeout: %+v (error %q)", d, deref(d.Error))
	}
	if st := stateOf(t, pool, hook); st.LastDeliveryStatus != nil || st.ConsecutiveFailures != 1 {
		t.Fatalf("state %+v", st)
	}

	rc.setRespond(respondStatus(201, ""))
	c.Advance(30 * time.Second)
	runOnce(t, s)
	d = onlyDelivery(t, pool, hook)
	if d.Status != "succeeded" || d.Attempts != 2 || d.Error != nil {
		t.Fatalf("after retry: %+v", d)
	}
	if st := stateOf(t, pool, hook); st.ConsecutiveFailures != 0 || *st.LastDeliveryStatus != 201 || st.LastDeliveryError != nil {
		t.Fatalf("state after success %+v", st)
	}
}

func TestRetryAfterHoldsWholeQueue(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	rc := newReceiver(t)
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	first := seedClip(t, pool, clipSeed{})
	second := seedClip(t, pool, clipSeed{})
	claim(t, s, first.ID, "")
	claim(t, s, second.ID, "")

	rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	})
	runOnce(t, s)
	want := c.Now().Add(120 * time.Second)
	for _, d := range deliveries(t, pool, hook) {
		if d.Status != "pending" || d.NextAttemptAt.Before(want) {
			t.Fatalf("delivery %+v not held until %v", d, want)
		}
	}
	if res := runOnce(t, s); res.Worked {
		t.Fatal("held queue delivered early")
	}

	// A body retry_after below the floor is clamped to one second.
	c.Advance(120 * time.Second)
	rc.setRespond(respondStatus(429, `{"retry_after":0.25,"global":false}`))
	runOnce(t, s)
	held := deliveries(t, pool, hook)
	if !held[0].NextAttemptAt.Equal(c.Now().Add(time.Second)) || held[1].NextAttemptAt.Before(c.Now().Add(time.Second)) {
		t.Fatalf("retry_after not clamped to 1s: %+v", held)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	var stolen atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen.Add(1) }))
	t.Cleanup(target.Close)
	rc := newReceiver(t)
	rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	})
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "secret", true)
	claim(t, s, clip.ID, "")

	runOnce(t, s)
	if stolen.Load() != 0 {
		t.Fatal("redirect was followed")
	}
	d := onlyDelivery(t, pool, hook)
	if d.Status != "pending" || d.ResponseStatus != nil || !strings.Contains(*d.Error, "redirect") ||
		strings.Contains(*d.Error, rc.URL) {
		t.Fatalf("delivery %+v (error %q)", d, deref(d.Error))
	}
	if !d.NextAttemptAt.Equal(c.Now().Add(30 * time.Second)) {
		t.Fatalf("redirect not retried on schedule: %v", d.NextAttemptAt)
	}
}

func TestDeletedWebhookMidRetry(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	rc := newReceiver(t)
	rc.setRespond(respondStatus(500, ""))
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")

	runOnce(t, s)
	if d := onlyDelivery(t, pool, hook); d.Status != "pending" || *d.Error != "Endpoint responded 500" {
		t.Fatalf("delivery %+v", d)
	}
	if err := s.Delete(context.Background(), hook); err != nil {
		t.Fatal(err)
	}
	c.Advance(time.Minute)
	if res := runOnce(t, s); res.Worked || !res.NextRunAt.IsZero() {
		t.Fatalf("deleted webhook still delivers: %+v", res)
	}
	if n := len(rc.got()); n != 1 {
		t.Fatalf("receiver got %d requests", n)
	}

	// Deleted while its request is in flight: the result has nowhere to go
	// and is dropped without error.
	hook = insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")
	rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := pool.Exec(context.Background(), `delete from webhook where id = $1`, hook); err != nil {
			t.Error(err)
		}
		w.WriteHeader(500)
	})
	if res := runOnce(t, s); !res.Worked {
		t.Fatalf("in-flight run: %+v", res)
	}
	if rows := deliveries(t, pool, hook); len(rows) != 0 {
		t.Fatalf("rows survived: %+v", rows)
	}
}

func TestUnannounceableClipIsDroppedAndPausedWebhookHolds(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	rc := newReceiver(t)
	clip := seedClip(t, pool, clipSeed{})
	paused := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", false)
	active := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	claim(t, s, clip.ID, "")

	if _, err := pool.Exec(context.Background(), `update clip set privacy = 'unlisted' where id = $1`, clip.ID); err != nil {
		t.Fatal(err)
	}
	runOnce(t, s)
	if len(rc.got()) != 0 {
		t.Fatal("unannounceable clip was sent")
	}
	if d := onlyDelivery(t, pool, active); d.Status != "failed" || *d.Error != "Clip is no longer announceable" || d.Attempts != 0 {
		t.Fatalf("active delivery %+v", d)
	}
	if res := runOnce(t, s); res.Worked {
		t.Fatal("paused webhook's delivery ran")
	}
	if d := onlyDelivery(t, pool, paused); d.Status != "pending" {
		t.Fatalf("paused delivery %+v", d)
	}

	// Re-enabling releases the held delivery.
	if _, err := pool.Exec(context.Background(), `update clip set privacy = 'public' where id = $1`, clip.ID); err != nil {
		t.Fatal(err)
	}
	enabled := true
	if _, err := s.Update(context.Background(), paused, UpdateInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	runOnce(t, s)
	if d := onlyDelivery(t, pool, paused); d.Status != "succeeded" {
		t.Fatalf("resumed delivery %+v", d)
	}
}

func TestWorkerStartWakeStop(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	got := make(chan string, 4)
	rc := newReceiver(t)
	rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get(DeliveryHeader)
	})
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)

	s.Start()
	n := claim(t, s, clip.ID, "")
	s.WakeClaimedClipPublishedDeliveries(n)
	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not deliver after wake")
	}
	s.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for onlyDelivery(t, pool, hook).Status != "succeeded" {
		if time.Now().After(deadline) {
			t.Fatal("delivery not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServiceTestSendsTestEnvelopes(t *testing.T) {
	pool := testutil.DB(t)
	c := newClock()
	s := newTestService(t, pool, c, 0)
	rc := newReceiver(t)
	generic := insertWebhook(t, pool, ProviderGeneric, rc.URL+"/g", "k", false)
	discord := insertWebhook(t, pool, ProviderDiscord, rc.URL+"/api/webhooks/1/t", "", true)

	res, err := s.Test(context.Background(), generic)
	if err != nil || !res.OK || res.Status != 204 {
		t.Fatalf("generic test: %+v %v", res, err)
	}
	req := rc.last(t)
	checkSchema(t, "WebhookTestPayload", req.Body)
	var body TestPayload
	json.Unmarshal(req.Body, &body) //nolint:errcheck
	if body.Event != EventTest || req.Header.Get(EventHeader) != EventTest ||
		req.Header.Get(DeliveryHeader) != body.DeliveryID || !time.Time(body.Timestamp).Equal(c.Now()) ||
		req.Header.Get(SignatureHeader) != Sign(req.Body, "k") {
		t.Fatalf("test envelope %s headers %v", req.Body, req.Header)
	}

	rc.setRespond(respondStatus(200, `{"id":"5"}`))
	if res, err := s.Test(context.Background(), discord); err != nil || !res.OK {
		t.Fatalf("discord test: %+v %v", res, err)
	}
	req = rc.last(t)
	checkSchema(t, "WebhookMessagePayload", req.Body)
	if string(req.Body) != `{"content":"`+TestMessageContent+`"}` || req.Query.Get("wait") != "true" {
		t.Fatalf("test message %s %v", req.Body, req.Query)
	}

	// Never recorded.
	for _, id := range []string{generic, discord} {
		if st := stateOf(t, pool, id); st.LastDeliveryAt != nil || st.ConsecutiveFailures != 0 {
			t.Fatalf("test was recorded: %+v", st)
		}
		if rows := deliveries(t, pool, id); len(rows) != 0 {
			t.Fatalf("test queued deliveries: %+v", rows)
		}
	}
	if _, err := s.Test(context.Background(), "00000000-0000-4000-8000-000000000001"); err != ErrNotFound {
		t.Fatalf("unknown webhook: %v", err)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
