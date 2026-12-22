package clipsapi_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/api/clipsapi"
	"github.com/elster-works/funkbild/server/internal/clipops"
	"github.com/elster-works/funkbild/server/internal/clipops/clipopstest"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// statementCounter counts every statement any connection of the pool runs,
// BEGIN and COMMIT included.
type statementCounter struct{ n atomic.Int64 }

func (c *statementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *statementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type fixture struct {
	testutil.Site
	stmts    *statementCounter
	storage  *storage.Storage
	hub      *clips.Hub
	media    *clipopstest.Media
	hooks    *clipopstest.Webhooks
	shutdown chan struct{}
}

func newFixture(t *testing.T) *fixture { return newFixtureWith(t, 0) }

// newFixtureWith serves the package's routes behind the same middleware
// stack as the real server, so flushing and headers are tested through the
// wrapping writers.
func newFixtureWith(t *testing.T, heartbeat time.Duration) *fixture {
	t.Helper()
	return newFixtureOpts(t, fixtureOptions{heartbeat: heartbeat})
}

// fixtureOptions override the server's intervals and limits.
type fixtureOptions struct {
	heartbeat  time.Duration
	maxStreams int
	// timeouts replace httpx.DefaultTimeouts when set.
	timeouts *httpx.Timeouts
}

func newFixtureOpts(t *testing.T, opts fixtureOptions) *fixture {
	t.Helper()
	url := testutil.DatabaseURL(t)
	cfg, err := pgxpool.ParseConfig(url)
	testutil.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	stmts := &statementCounter{}
	cfg.ConnConfig.Tracer = stmts
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	testutil.NoError(t, err)
	t.Cleanup(pool.Close)

	log := logx.Discard()
	st, err := storage.New(testutil.Env(t, url, nil).Storage, pool, log)
	testutil.NoError(t, err)
	gameService := games.New(games.Options{Pool: pool, Logger: log})
	t.Cleanup(gameService.Close)
	f := &fixture{
		stmts:    stmts,
		storage:  st,
		hub:      clips.NewHub(pool, log),
		media:    &clipopstest.Media{},
		hooks:    &clipopstest.Webhooks{},
		shutdown: make(chan struct{}),
	}
	sessions := testutil.Sessions(pool)
	ops := &clipops.Service{
		Pool: pool, Storage: st, Games: gameService, Hub: f.hub,
		Media: f.media, Uploads: clipopstest.NewUploads(pool, st, f.hub, f.media, log), Webhooks: f.hooks,
	}
	router := httpx.NewRouter("/api/v1")
	clipsapi.API{
		Pool: pool, Sessions: sessions, Clips: clips.NewStore(pool), Hub: f.hub, Ops: ops,
		Shutdown: f.shutdown, Heartbeat: opts.heartbeat, MaxStreams: opts.maxStreams, Log: log,
	}.Register(router)

	handler := sessions.Attach(router)
	handler = httpx.PrivateByDefault(handler)
	handler = httpx.CSRF(nil, handler)
	handler = httpx.SecureHeaders(handler)
	handler = httpx.CORS(nil, handler)
	timeouts := httpx.DefaultTimeouts
	if opts.timeouts != nil {
		timeouts = *opts.timeouts
	}
	handler = httpx.ObserveWithTimeouts(log, timeouts, handler)
	f.Site = testutil.ServeSite(t, pool, handler)

	return f
}

// clipSeed describes a clip row. Zero values give a ready, public video of
// 30 s with a committed source, published an hour ago.
type clipSeed struct {
	Author        string
	Title         string
	Privacy       string
	Status        string
	MediaKind     string
	NoSource      bool
	SourceKey     string
	DurationMs    *int32
	TrimStartMs   *int32
	TrimEndMs     *int32
	CutKey        *string
	ThumbKey      *string
	ThumbTimeMs   *int32
	FailureReason *string
	EncodeRun     bool
	EncodeRequest bool
	Unpublished   bool
	Dismissed     bool
}

func (f *fixture) clip(s clipSeed) string {
	f.T.Helper()
	if s.Title == "" {
		s.Title = "clip"
	}
	if s.Privacy == "" {
		s.Privacy = clips.PrivacyPublic
	}
	if s.Status == "" {
		s.Status = clips.StatusReady
	}
	if s.MediaKind == "" {
		s.MediaKind = clips.MediaVideo
	}
	if s.DurationMs == nil && s.MediaKind == clips.MediaVideo {
		s.DurationMs = new(int32(30000))
	}
	id := testutil.Value[string](f.T, f.Pool, `
		insert into clip (author_id, title, privacy, status, media_kind, duration_ms, source_duration_ms,
			trim_start_ms, trim_end_ms, cut_key, thumb_key, thumb_time_ms, failure_reason,
			encode_run_id, encode_request_id, published_at, queue_dismissed_at)
		values ($1, $2, $3, $4, $5, $6, $6, $7, $8, $9, $10, $11, $12,
			case when $13 then gen_random_uuid() end, case when $14 then gen_random_uuid() end,
			case when $15 then null else date_trunc('milliseconds', now() - interval '1 hour') end,
			case when $16 then now() end)
		returning id`,
		s.Author, s.Title, s.Privacy, s.Status, s.MediaKind, s.DurationMs,
		s.TrimStartMs, s.TrimEndMs, s.CutKey, s.ThumbKey, s.ThumbTimeMs, s.FailureReason,
		s.EncodeRun, s.EncodeRequest, s.Unpublished, s.Dismissed,
	)
	if !s.NoSource {
		key := s.SourceKey
		if key == "" {
			key = storage.ClipAssetDir(id) + "/source.mp4"
		}
		f.Exec(`update clip set source_key = $2, source_content_type = $3, source_size_bytes = 1234 where id = $1`,
			id, key, sourceContentType(s.MediaKind))
	}
	return id
}

func sourceContentType(kind string) string {
	if kind == clips.MediaImage {
		return "image/png"
	}
	return "video/mp4"
}

func (f *fixture) rendition(clipID, name string, og bool) string {
	f.T.Helper()
	key := storage.ClipAssetDir(clipID) + "/" + name + ".mp4"
	f.Exec(`insert into clip_rendition (clip_id, name, is_og, height, width, fps, storage_key, codecs, size_bytes)
		values ($1, $2, $3, 720, 1280, 60, $4, 'avc1.64001f', 100)`, clipID, name, og, key)
	return key
}

func (f *fixture) game(name, slug string) string {
	f.T.Helper()
	return testutil.Value[string](f.T, f.Pool,
		`insert into game (source, name, name_key, slug) values ('custom', $1, $2, $3) returning id`, name, *games.NameKey(&name), slug)
}

// statements runs fn and returns how many statements it sent.
func (f *fixture) statements(fn func()) int64 {
	before := f.stmts.n.Load()
	fn()
	return f.stmts.n.Load() - before
}

// nextEvent waits for one hub event.
func nextEvent(t *testing.T, sub *clips.Subscription) clips.QueueEvent {
	t.Helper()
	select {
	case e, ok := <-sub.Events():
		if !ok {
			t.Fatal("subscription closed")
		}
		return e
	case <-time.After(2 * time.Second):
		t.Fatal("no queue event")
	}
	return nil
}
