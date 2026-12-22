package webhooks

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/work"
)

const testOrigin = "https://funkbild.example"

// clock is a settable time source shared by the service and the sender.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

// newClock starts a minute ahead of real time, so rows whose
// next_attempt_at defaults to the database's now() are already due, at a
// millisecond boundary so stored timestamps compare equal.
func newClock() *clock {
	return &clock{now: time.Now().Add(time.Minute).Truncate(time.Millisecond).UTC()}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newTestService(t *testing.T, pool *pgxpool.Pool, c *clock, timeout time.Duration) *Service {
	t.Helper()
	opts := Options{
		Pool:            pool,
		PublicServerURL: testOrigin + "/",
		Log:             logx.Discard(),
		RequestTimeout:  timeout,
	}
	if c != nil {
		opts.Now = c.Now
	}
	s := New(opts)
	t.Cleanup(s.Stop)
	return s
}

// runOnce is one worker step.
func runOnce(t *testing.T, s *Service) work.RunResult {
	t.Helper()
	res, err := s.deliverNextPending(context.Background())
	if err != nil {
		t.Fatalf("deliverNextPending: %v", err)
	}
	return res
}

type clipFixture struct {
	ID, AuthorID, AuthorUsername, GameSlug string
}

type clipSeed struct {
	privacy, status   string
	noOG, noGame      bool
	announcementsOff  bool
	authorDisabled    bool
	noThumb           bool
	authorUsername    string
	authorDisplayName string
}

func seedClip(t *testing.T, pool *pgxpool.Pool, seed clipSeed) clipFixture {
	t.Helper()
	ctx := context.Background()
	if seed.privacy == "" {
		seed.privacy = "public"
	}
	if seed.status == "" {
		seed.status = "ready"
	}
	status := "active"
	if seed.authorDisabled {
		status = "disabled"
	}
	author := testutil.CreateUser(t, pool, testutil.UserOptions{
		Username: seed.authorUsername, DisplayName: seed.authorDisplayName, Status: status,
	})
	if seed.announcementsOff {
		testutil.Exec(t, pool, `update "user" set clip_announcements_enabled = false where id = $1`, author.ID)
	}
	f := clipFixture{AuthorID: author.ID, AuthorUsername: author.Username}
	var gameID, gameName, gameKey *string
	if !seed.noGame {
		f.GameSlug = "deep-rock-" + strings.ToLower(httpx.NewUUID()[:8])
		id := testutil.Value[string](t, pool, `
			insert into game (source, name, name_key, slug) values ('custom', 'Deep Rock', 'deep rock', $1)
			returning id`, f.GameSlug)
		name := "Deep Rock"
		key := "deep rock"
		gameID, gameName, gameKey = &id, &name, &key
	}
	var thumb *string
	if !seed.noThumb {
		key := "thumbs/" + httpx.NewUUID() + ".jpg"
		thumb = &key
	}
	published := time.Date(2026, 2, 28, 10, 0, 0, 0, time.UTC)
	testutil.NoError(t, pool.QueryRow(ctx, `
		insert into clip (author_id, title, description, privacy, status, media_kind, game_id, game, game_key,
			published_at, thumb_key, duration_ms, source_key, source_content_type, width, height)
		values ($1, 'Triple kill', 'so clean', $2, $3, 'video', $4, $5, $6, $7, $8, 30500,
			'clips/source.mp4', 'video/mp4', 1920, 1080)
		returning id`,
		author.ID, seed.privacy, seed.status, gameID, gameName, gameKey, published, thumb).Scan(&f.ID))
	testutil.Exec(t, pool, `
		insert into clip_rendition (clip_id, name, is_og, height, width, fps, storage_key, codecs, size_bytes)
		values ($1, '1080p60', false, 1080, 1920, 60, 'r/1080.mp4', 'avc1.640028', 10),
			($1, '720p30', $2, 720, 1280, 30, 'r/720.mp4', 'avc1.64001f', 5)`,
		f.ID, !seed.noOG)
	return f
}

func insertWebhook(t *testing.T, pool *pgxpool.Pool, provider, url, secret string, enabled bool) string {
	t.Helper()
	return testutil.Value[string](t, pool, `
		insert into webhook (name, provider, url, secret, enabled) values ('hook', $1, $2, $3, $4)
		returning id`, provider, url, db.NullIfEmpty(secret), enabled)
}

type deliveryRow struct {
	ID             string
	Status         string
	Attempts       int
	NextAttemptAt  time.Time
	ResponseStatus *int
	MessageID      *string
	Error          *string
	DeliveredAt    *time.Time
	CreatedAt      time.Time
}

func deliveries(t *testing.T, pool *pgxpool.Pool, webhookID string) []deliveryRow {
	t.Helper()
	rows, err := db.Collect(t.Context(), pool, pgx.RowToStructByPos[deliveryRow], `
		select id, status, attempts, next_attempt_at, response_status, discord_message_id, error,
			delivered_at, created_at
		from webhook_delivery where webhook_id = $1 order by created_at, id`, webhookID)
	testutil.NoError(t, err)
	return rows
}

func onlyDelivery(t *testing.T, pool *pgxpool.Pool, webhookID string) deliveryRow {
	t.Helper()
	rows := deliveries(t, pool, webhookID)
	if len(rows) != 1 {
		t.Fatalf("deliveries for %s: got %d, want 1", webhookID, len(rows))
	}
	return rows[0]
}

type webhookState struct {
	LastDeliveryAt      *time.Time
	LastDeliveryStatus  *int
	LastDeliveryError   *string
	ConsecutiveFailures int
	DeliverAfter        *time.Time
}

func stateOf(t *testing.T, pool *pgxpool.Pool, webhookID string) webhookState {
	t.Helper()
	var s webhookState
	testutil.NoError(t, pool.QueryRow(context.Background(), `
		select last_delivery_at, last_delivery_status, last_delivery_error, consecutive_failures, deliver_after
		from webhook where id = $1`, webhookID).Scan(
		&s.LastDeliveryAt, &s.LastDeliveryStatus, &s.LastDeliveryError, &s.ConsecutiveFailures, &s.DeliverAfter))
	return s
}

// received is one request a receiver got.
type received struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   []byte
}

// receiver is an httptest endpoint whose answer the test sets per request.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	requests []received
	respond  func(w http.ResponseWriter, r *http.Request)
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	rc := &receiver{respond: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }}
	rc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rc.mu.Lock()
		rc.requests = append(rc.requests, received{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone(), Body: body,
		})
		respond := rc.respond
		rc.mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(rc.Close)
	return rc
}

func (rc *receiver) setRespond(fn func(w http.ResponseWriter, r *http.Request)) {
	rc.mu.Lock()
	rc.respond = fn
	rc.mu.Unlock()
}

func (rc *receiver) got() []received {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]received(nil), rc.requests...)
}

func (rc *receiver) last(t *testing.T) received {
	t.Helper()
	all := rc.got()
	if len(all) == 0 {
		t.Fatal("receiver got no request")
	}
	return all[len(all)-1]
}

func respondStatus(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck
	}
}
