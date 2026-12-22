package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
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

	// A cancelled worker step must leave this delivery for the live worker.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := s.deliverNextPending(ctx); !errors.Is(err, context.Canceled) || r.Worked {
		t.Fatalf("cancelled step = %+v, %v", r, err)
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
	schema, invalid := spectest.CheckPayload(t, "WebhookClipPublishedPayload", req.Body)
	// Unlike API responses, webhook links cannot be relative.
	invalid["clip"].(map[string]any)["url"] = "/relative"
	if schema.Validate(invalid) == nil {
		t.Error("webhook schema accepted a relative clip URL")
	}

	var body ClipPublishedPayload
	testutil.NoError(t, json.Unmarshal(req.Body, &body))
	thumbKey := testutil.Value[string](t, pool, `select thumb_key from clip where id = $1`, clip.ID)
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
	case *body.Clip.ThumbnailURL != testOrigin+"/api/v1/clips/"+clip.ID+"/media/thumbnail?v="+clips.AssetVersion(thumbKey):
		t.Errorf("thumbnail %s", *body.Clip.ThumbnailURL)
	case *body.Clip.VideoURL != testOrigin+"/api/v1/clips/"+clip.ID+"/media/renditions/720p30?v="+clips.AssetVersion("r/720.mp4"):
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
	spectest.CheckPayload(t, "WebhookClipPublishedPayload", req.Body)
	var body ClipPublishedPayload
	testutil.NoError(t, json.Unmarshal(req.Body, &body))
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
	spectest.CheckPayload(t, "WebhookMessagePayload", req.Body)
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

type deliveryFixture struct {
	*Service
	clock          *clock
	rc             *receiver
	clipID, hookID string
}

func queueDelivery(t *testing.T, timeout time.Duration, secret string) deliveryFixture {
	t.Helper()
	pool := testutil.DB(t)
	c, rc := newClock(), newReceiver(t)
	s := newTestService(t, pool, c, timeout)
	clip := seedClip(t, pool, clipSeed{})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, secret, true)
	if n := claim(t, s, clip.ID, ""); n != 1 {
		t.Fatalf("claimed %d deliveries, want one", n)
	}
	return deliveryFixture{Service: s, clock: c, rc: rc, clipID: clip.ID, hookID: hook}
}

func TestOptOutStopsPendingRetry(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(respondStatus(500, "retry"))
	runOnce(t, f.Service)
	testutil.Exec(t, f.pool, `update "user" set clip_announcements_enabled=false where id=(select author_id from clip where id=$1)`, f.clipID)
	f.clock.Advance(30 * time.Second)
	runOnce(t, f.Service)
	if d := onlyDelivery(t, f.pool, f.hookID); d.Status != "failed" || d.Attempts != 1 || len(f.rc.got()) != 1 {
		t.Fatalf("retried after opt-out: %+v", d)
	}
}

func TestRetryScheduleAndGiveUp(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(respondStatus(500, "boom"))

	deliveryID := ""
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		if res := runOnce(t, f.Service); !res.Worked {
			t.Fatalf("attempt %d did not run: %+v", attempt, res)
		}
		d := onlyDelivery(t, f.pool, f.hookID)
		if deliveryID == "" {
			deliveryID = d.ID
		}
		if got := f.rc.last(t).Header.Get(DeliveryHeader); got != deliveryID {
			t.Fatalf("attempt %d delivery header %s, want stable %s", attempt, got, deliveryID)
		}
		st := stateOf(t, f.pool, f.hookID)
		if d.Attempts != attempt || *d.ResponseStatus != 500 || *d.Error != "500: boom" ||
			st.ConsecutiveFailures != attempt || *st.LastDeliveryError != "500: boom" {
			t.Fatalf("attempt %d: delivery %+v state %+v", attempt, d, st)
		}
		if attempt < MaxAttempts {
			want := f.clock.Now().Add(time.Duration(attempt) * 30 * time.Second)
			if d.Status != "pending" || !d.NextAttemptAt.Equal(want) {
				t.Fatalf("attempt %d: %s next %v, want pending at %v", attempt, d.Status, d.NextAttemptAt, want)
			}
			// Not due yet: the worker reports when it will be.
			if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.Equal(want) {
				t.Fatalf("attempt %d early run: %+v", attempt, res)
			}
			f.clock.Advance(time.Duration(attempt) * 30 * time.Second)
		} else if d.Status != "failed" {
			t.Fatalf("after %d attempts status %s, want failed", attempt, d.Status)
		}
	}
	if n := len(f.rc.got()); n != MaxAttempts {
		t.Fatalf("receiver got %d requests, want %d", n, MaxAttempts)
	}
	f.clock.Advance(time.Hour)
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.IsZero() {
		t.Fatalf("gave-up delivery still scheduled: %+v", res)
	}
	// The ledger row stays, so the clip is never claimed again for it.
	if n := claim(t, f.Service, f.clipID, ""); n != 0 {
		t.Fatalf("re-claim after give-up: %d", n)
	}
}

func TestRetryAfterTimeoutThenSuccess(t *testing.T) {
	f := queueDelivery(t, 150*time.Millisecond, "")
	f.rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})

	runOnce(t, f.Service)
	d := onlyDelivery(t, f.pool, f.hookID)
	if d.Status != "pending" || d.ResponseStatus != nil || !strings.Contains(*d.Error, "timed out") ||
		!d.NextAttemptAt.Equal(f.clock.Now().Add(30*time.Second)) {
		t.Fatalf("after timeout: %+v (error %q)", d, deref(d.Error))
	}
	if st := stateOf(t, f.pool, f.hookID); st.LastDeliveryStatus != nil || st.ConsecutiveFailures != 1 {
		t.Fatalf("state %+v", st)
	}

	f.rc.setRespond(respondStatus(201, ""))
	f.clock.Advance(30 * time.Second)
	runOnce(t, f.Service)
	d = onlyDelivery(t, f.pool, f.hookID)
	if d.Status != "succeeded" || d.Attempts != 2 || d.Error != nil {
		t.Fatalf("after retry: %+v", d)
	}
	if st := stateOf(t, f.pool, f.hookID); st.ConsecutiveFailures != 0 || *st.LastDeliveryStatus != 201 || st.LastDeliveryError != nil {
		t.Fatalf("state after success %+v", st)
	}
}

func TestRateLimitHoldsWholeQueue(t *testing.T) {
	f := queueDelivery(t, 0, "")
	header := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	}
	// The body cannot request less than a second or more than 15 minutes.
	// Even the last failed attempt must hold the other queued deliveries.
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		delay := time.Second
		switch attempt {
		case 1:
			f.rc.setRespond(header)
			delay = 120 * time.Second
		case 2:
			// A limit without a wait lasts as long as the attempt's backoff.
			f.rc.setRespond(respondStatus(429, "slow down"))
			delay = 60 * time.Second
		case MaxAttempts:
			f.rc.setRespond(respondStatus(429, `{"retry_after":3600}`))
			delay = 15 * time.Minute
		default:
			f.rc.setRespond(respondStatus(429, `{"retry_after":0.25,"global":false}`))
		}
		if res := runOnce(t, f.Service); !res.Worked {
			t.Fatalf("attempt %d did not run: %+v", attempt, res)
		}
		want := f.clock.Now().Add(delay)
		if st := stateOf(t, f.pool, f.hookID); st.DeliverAfter == nil || !st.DeliverAfter.Equal(want) {
			t.Fatalf("attempt %d: webhook held until %v, want %v", attempt, st.DeliverAfter, want)
		}
		// A clip published during the pause waits like the older ones.
		later := seedClip(t, f.pool, clipSeed{})
		if n := claim(t, f.Service, later.ID, ""); n != 1 {
			t.Fatalf("attempt %d: claimed %d deliveries, want one", attempt, n)
		}
		rows := deliveries(t, f.pool, f.hookID)
		if len(rows) != attempt+1 || rows[0].Attempts != attempt {
			t.Fatalf("attempt %d: deliveries %+v", attempt, rows)
		}
		for _, row := range rows[1:] {
			if row.Attempts != 0 {
				t.Fatalf("attempt %d: a younger delivery overtook the oldest: %+v", attempt, rows)
			}
		}
		if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.Equal(want) {
			t.Fatalf("attempt %d: expected next run at %v, got %+v", attempt, want, res)
		}
		f.clock.Advance(delay)
	}
	if d := deliveries(t, f.pool, f.hookID)[0]; d.Status != "failed" {
		t.Fatalf("first delivery after %d attempts: %+v", MaxAttempts, d)
	}
	f.rc.setRespond(respondStatus(204, ""))
	for range MaxAttempts {
		runOnce(t, f.Service)
	}
	for _, d := range deliveries(t, f.pool, f.hookID)[1:] {
		if d.Status != "succeeded" || d.Attempts != 1 {
			t.Fatalf("delivery after the pause: %+v", d)
		}
	}
}

func TestRateLimitLeavesOtherDestinationsAlone(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(429)
	})
	runOnce(t, f.Service)

	other := newReceiver(t)
	otherID := insertWebhook(t, f.pool, ProviderGeneric, other.URL, "", true)
	clip := seedClip(t, f.pool, clipSeed{})
	if n := claim(t, f.Service, clip.ID, ""); n != 2 {
		t.Fatalf("claimed %d deliveries, want 2", n)
	}
	if res := runOnce(t, f.Service); !res.Worked {
		t.Fatalf("the other destination waits too: %+v", res)
	}
	if d := onlyDelivery(t, f.pool, otherID); d.Status != "succeeded" || len(f.rc.got()) != 1 {
		t.Fatalf("other destination %+v, limited one got %d requests", d, len(f.rc.got()))
	}
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.Equal(f.clock.Now().Add(10*time.Minute)) {
		t.Fatalf("limited destination: %+v", res)
	}

	// Saving the same URL keeps the pause; another endpoint starts afresh.
	url := f.rc.URL
	_, err := f.Update(t.Context(), f.hookID, UpdateInput{URL: &url})
	testutil.NoError(t, err)
	if st := stateOf(t, f.pool, f.hookID); st.DeliverAfter == nil {
		t.Fatal("an unchanged URL ended the pause")
	}
	moved := other.URL + "/moved"
	_, err = f.Update(t.Context(), f.hookID, UpdateInput{URL: &moved})
	testutil.NoError(t, err)
	if st := stateOf(t, f.pool, f.hookID); st.DeliverAfter != nil {
		t.Fatalf("a new URL is still held until %v", st.DeliverAfter)
	}
	for range 2 {
		runOnce(t, f.Service)
	}
	for _, d := range deliveries(t, f.pool, f.hookID) {
		if d.Status != "succeeded" {
			t.Fatalf("delivery to the new URL: %+v", d)
		}
	}
}

// The pause belongs to the endpoint that asked for it, not to the one an admin
// switched to while the request was out.
func TestRateLimitOfReplacedURLIsIgnored(t *testing.T) {
	f := queueDelivery(t, 0, "")
	moved := f.rc.URL + "/moved"
	f.rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := f.Update(context.Background(), f.hookID, UpdateInput{URL: &moved}); err != nil {
			t.Error(err)
		}
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(429)
	})
	runOnce(t, f.Service)
	f.rc.setRespond(respondStatus(204, ""))
	if res := runOnce(t, f.Service); !res.Worked {
		t.Fatalf("the new URL inherited the pause: %+v", res)
	}
	if d := onlyDelivery(t, f.pool, f.hookID); d.Status != "succeeded" || d.Attempts != 2 || f.rc.last(t).Path != "/moved" {
		t.Fatalf("delivery %+v to %s", d, f.rc.last(t).Path)
	}
}

func TestTestDeliveryRespectsRateLimit(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(429)
	})
	res, err := f.Test(t.Context(), f.hookID)
	if err != nil || res.OK || res.Status != 429 {
		t.Fatalf("limited test: %+v, %v", res, err)
	}
	// The announcements queued behind it wait as well.
	want := f.clock.Now().Add(90 * time.Second)
	if run := runOnce(t, f.Service); run.Worked || !run.NextRunAt.Equal(want) {
		t.Fatalf("queue after a limited test: %+v, want next run at %v", run, want)
	}
	f.clock.Advance(30 * time.Second)
	res, err = f.Test(t.Context(), f.hookID)
	if err != nil || res.OK || res.StatusPtr() != nil || !strings.Contains(res.Error, "another 60 s") {
		t.Fatalf("test during the pause: %+v, %v", res, err)
	}
	if n := len(f.rc.got()); n != 1 {
		t.Fatalf("endpoint got %d requests during its pause, want 1", n)
	}
	f.clock.Advance(time.Minute)
	f.rc.setRespond(respondStatus(204, ""))
	if res, err = f.Test(t.Context(), f.hookID); err != nil || !res.OK {
		t.Fatalf("test after the pause: %+v, %v", res, err)
	}
}

// Postgres text holds neither NUL nor invalid UTF-8, and an endpoint can answer
// with both.
func TestBinaryErrorIsRecorded(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(respondStatus(502, "\x00bad\xff\xfe"+strings.Repeat("ü", 300)))
	other := newReceiver(t)
	otherID := insertWebhook(t, f.pool, ProviderGeneric, other.URL, "", true)
	claim(t, f.Service, f.clipID, "")

	for range 2 {
		if res := runOnce(t, f.Service); !res.Worked {
			t.Fatalf("worker is stuck: %+v", res)
		}
	}
	want := "502: bad\uFFFD" + strings.Repeat("ü", 196)
	if d := onlyDelivery(t, f.pool, f.hookID); d.Status != "pending" || d.Attempts != 1 || deref(d.Error) != want {
		t.Fatalf("delivery %+v (error %q)", d, deref(d.Error))
	}
	if st := stateOf(t, f.pool, f.hookID); deref(st.LastDeliveryError) != want {
		t.Fatalf("webhook error %q", deref(st.LastDeliveryError))
	}
	if d := onlyDelivery(t, f.pool, otherID); d.Status != "succeeded" {
		t.Fatalf("other destination %+v", d)
	}
}

// Whatever keeps Postgres from storing an outcome, the message is out: it must
// not be sent again, and the other destinations must not wait for it.
func TestUnrecordedDeliveryIsSetAside(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(respondStatus(200, ""))
	other := newReceiver(t)
	otherID := insertWebhook(t, f.pool, ProviderGeneric, other.URL, "", true)
	gone := seedClip(t, f.pool, clipSeed{})
	claim(t, f.Service, gone.ID, "")
	claim(t, f.Service, f.clipID, "")
	testutil.Exec(t, f.pool, `update clip set privacy = 'private' where id = $1`, gone.ID)
	testutil.Exec(t, f.pool, `alter table webhook_delivery add constraint refuse
		check (webhook_id <> '`+f.hookID+`' or status = 'pending') not valid`)

	for range 4 {
		if res := runOnce(t, f.Service); !res.Worked {
			t.Fatalf("a delivery is waiting: %+v", res)
		}
	}
	if len(f.rc.got()) != 1 || len(other.got()) != 1 {
		t.Fatalf("requests: %d and %d, want one each", len(f.rc.got()), len(other.got()))
	}
	for _, d := range deliveries(t, f.pool, otherID) {
		if d.Status == "pending" {
			t.Fatalf("other destination %+v", d)
		}
	}
	sentAt := f.clock.Now()
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.Equal(sentAt.Add(retryBackoff)) {
		t.Fatalf("next recording: %+v", res)
	}
	f.clock.Advance(retryBackoff)
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.Equal(sentAt.Add(2*retryBackoff)) {
		t.Fatalf("recording that failed again: %+v", res)
	}

	testutil.Exec(t, f.pool, `alter table webhook_delivery drop constraint refuse`)
	f.clock.Advance(retryBackoff)
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.IsZero() {
		t.Fatalf("after recording: %+v", res)
	}
	rows := deliveries(t, f.pool, f.hookID)
	if len(rows) != 2 || rows[0].Status != "succeeded" || rows[0].Attempts != 1 || !rows[0].DeliveredAt.Equal(sentAt) ||
		rows[1].Status != "failed" || rows[1].Attempts != 0 {
		t.Fatalf("recorded deliveries %+v", rows)
	}
	if n := len(f.rc.got()); n != 1 {
		t.Fatalf("endpoint got %d requests, want 1", n)
	}
}

// The reconciliation scan runs once a minute, so only a timer set to the end of
// the pause delivers this soon.
func TestWorkerWakesWhenRateLimitEnds(t *testing.T) {
	pool := testutil.DB(t)
	s := newTestService(t, pool, nil, 0)
	rc := newReceiver(t)
	times := make(chan time.Time, 8)
	var limited atomic.Bool
	rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		times <- time.Now()
		if limited.CompareAndSwap(false, true) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
		}
	})
	hook := insertWebhook(t, pool, ProviderGeneric, rc.URL, "", true)
	next := func() time.Time {
		t.Helper()
		select {
		case at := <-times:
			return at
		case <-time.After(10 * time.Second):
			t.Fatal("no delivery")
			return time.Time{}
		}
	}
	s.WakeClaimedClipPublishedDeliveries(claim(t, s, seedClip(t, pool, clipSeed{}).ID, ""))
	s.Start()
	first := next()
	s.WakeClaimedClipPublishedDeliveries(claim(t, s, seedClip(t, pool, clipSeed{}).ID, ""))
	for range 2 {
		if gap := next().Sub(first); gap < 900*time.Millisecond {
			t.Fatalf("delivered %v into a one-second pause", gap)
		}
	}
	s.Stop()
	for _, d := range deliveries(t, pool, hook) {
		if d.Status != "succeeded" {
			t.Fatalf("delivery %+v", d)
		}
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	f := queueDelivery(t, 0, "secret")
	var stolen atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen.Add(1) }))
	t.Cleanup(target.Close)
	f.rc.setRespond(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	})

	runOnce(t, f.Service)
	if stolen.Load() != 0 {
		t.Fatal("redirect was followed")
	}
	d := onlyDelivery(t, f.pool, f.hookID)
	if d.Status != "pending" || d.ResponseStatus != nil || !strings.Contains(*d.Error, "redirect") ||
		strings.Contains(*d.Error, f.rc.URL) {
		t.Fatalf("delivery %+v (error %q)", d, deref(d.Error))
	}
	if !d.NextAttemptAt.Equal(f.clock.Now().Add(30 * time.Second)) {
		t.Fatalf("redirect not retried on schedule: %v", d.NextAttemptAt)
	}
}

func TestDeletedWebhookMidRetry(t *testing.T) {
	f := queueDelivery(t, 0, "")
	f.rc.setRespond(respondStatus(500, ""))

	runOnce(t, f.Service)
	if d := onlyDelivery(t, f.pool, f.hookID); d.Status != "pending" || *d.Error != "Endpoint responded 500" {
		t.Fatalf("delivery %+v", d)
	}
	testutil.NoError(t, f.Delete(t.Context(), f.hookID))
	f.clock.Advance(time.Minute)
	if res := runOnce(t, f.Service); res.Worked || !res.NextRunAt.IsZero() {
		t.Fatalf("deleted webhook still delivers: %+v", res)
	}
	if n := len(f.rc.got()); n != 1 {
		t.Fatalf("receiver got %d requests", n)
	}

	// Deleted while its request is in flight: the result has nowhere to go
	// and is dropped without error.
	f.hookID = insertWebhook(t, f.pool, ProviderGeneric, f.rc.URL, "", true)
	claim(t, f.Service, f.clipID, "")
	f.rc.setRespond(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := f.pool.Exec(context.Background(), `delete from webhook where id = $1`, f.hookID); err != nil {
			t.Error(err)
		}
		w.WriteHeader(500)
	})
	if res := runOnce(t, f.Service); !res.Worked {
		t.Fatalf("in-flight run: %+v", res)
	}
	if rows := deliveries(t, f.pool, f.hookID); len(rows) != 0 {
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

	testutil.Exec(t, pool, `update clip set privacy = 'unlisted' where id = $1`, clip.ID)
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
	testutil.Exec(t, pool, `update clip set privacy = 'public' where id = $1`, clip.ID)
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
	// Stop waits for the in-flight response to be recorded.
	if d := onlyDelivery(t, pool, hook); d.Status != "succeeded" || d.Attempts != 1 || len(rc.got()) != 1 {
		t.Fatalf("delivery after stop: %+v", d)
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
	testSchema, invalid := spectest.CheckPayload(t, "WebhookTestPayload", req.Body)
	for key, bad := range map[string]string{"event": EventClipPublished, "timestamp": "x", "deliveryId": "not-a-uuid"} {
		original := invalid[key]
		invalid[key] = bad
		if testSchema.Validate(invalid) == nil {
			t.Errorf("test payload accepted invalid %s", key)
		}
		invalid[key] = original
	}
	var body TestPayload
	testutil.NoError(t, json.Unmarshal(req.Body, &body))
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
	messageSchema, message := spectest.CheckPayload(t, "WebhookMessagePayload", req.Body)
	delete(message, "content")
	if messageSchema.Validate(message) == nil {
		t.Error("message schema accepted missing content")
	}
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
