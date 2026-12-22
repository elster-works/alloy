package mediaqueue

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// testTiers is a two-step ladder at the smallest height the config allows:
// same height, different frame rates, so it encodes "144p10" and "144p5".
const testTiers = `[{"height":144,"maxFps":10,"maxrateKbps":300},{"height":144,"maxFps":5,"maxrateKbps":200}]`

var (
	fixturesOnce sync.Once
	fixturesDir  string
	fixturesErr  error
)

// fixtureFiles generates the shared inputs once: a 1.5 s 256x144 10 fps
// H.264/AAC MP4, an audio-only "MP4", and a PNG screenshot.
func fixtureFiles(t *testing.T, tools *media.Tools) string {
	t.Helper()
	fixturesOnce.Do(func() {
		fixturesDir, fixturesErr = os.MkdirTemp("", "mediaqueue-fixtures-")
		if fixturesErr != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		runs := [][]string{
			{"-f", "lavfi", "-i", "testsrc=size=256x144:rate=10:duration=1.5",
				"-f", "lavfi", "-i", "sine=frequency=440:duration=1.5",
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", "video.mp4"},
			{"-f", "lavfi", "-i", "sine=frequency=440:duration=1.5", "-c:a", "aac", "-movflags", "+faststart", "-f", "mp4", "audio.mp4"},
			{"-f", "lavfi", "-i", "testsrc=size=96x64:rate=1:duration=1", "-frames:v", "1", "shot.png"},
		}
		for _, args := range runs {
			if fixturesErr = tools.RunFFmpeg(ctx, media.FFmpegRun{Args: args, Dir: fixturesDir, Timeout: time.Minute}); fixturesErr != nil {
				return
			}
		}
	})
	if fixturesErr != nil {
		t.Fatalf("generate fixtures: %v", fixturesErr)
	}
	return fixturesDir
}

func TestMain(m *testing.M) {
	code := m.Run()
	if fixturesDir != "" {
		os.RemoveAll(fixturesDir)
	}
	os.Exit(code)
}

type fixture struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	storage *storage.Storage
	config  *config.Store
	hub     *clips.Hub
	tools   *media.Tools
	user    auth.User
	files   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ffmpeg, ffprobe := testutil.FFmpegTools(t)
	tools := &media.Tools{FFmpeg: ffmpeg, FFprobe: ffprobe, Concurrency: 1, Logger: quietLog()}
	pool := testutil.DB(t)
	e := testutil.Env(t, pool.Config().ConnString(), map[string]string{"FUNKBILD_TRANSCODE_TIERS": testTiers})
	ctx := context.Background()
	st, err := storage.New(e.Storage, pool, quietLog())
	testutil.NoError(t, err)
	cfg, err := config.Load(ctx, pool, e, quietLog())
	testutil.NoError(t, err)
	return &fixture{
		t: t, ctx: ctx, pool: pool, storage: st, config: cfg,
		hub: clips.NewHub(pool, quietLog()), tools: tools,
		user:  testutil.CreateUser(t, pool, testutil.UserOptions{}),
		files: fixtureFiles(t, tools),
	}
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
}

func (f *fixture) newQueue(concurrency int) *Queue {
	return New(Deps{
		Pool: f.pool, Storage: f.storage, Tools: f.tools, Config: f.config, Hub: f.hub,
		Concurrency: concurrency, Log: quietLog(),
	})
}

func (f *fixture) start(q *Queue) {
	f.t.Helper()
	testutil.NoError(f.t, q.Start(f.ctx))
	f.t.Cleanup(q.Stop)
}

const noClaim action = "no claim"

// runNext checks a single claim and waits for the real worker to finish it.
// The scheduler stays stopped so that it cannot take the claim first.
func (f *fixture) runNext(q *Queue, want action) {
	f.t.Helper()
	claim, err := claimClipMedia(f.ctx, f.pool, q.snap.generation, nil)
	testutil.NoError(f.t, err)
	got := noClaim
	if claim != nil {
		got = actionFor(claim, q.snap)
	}
	if got != want {
		f.t.Fatalf("next action = %s, want %s", got, want)
	}
	if claim != nil {
		q.mu.Lock()
		q.startRunLocked(claim, q.snap)
		q.mu.Unlock()
		q.runs.Wait()
	}
}

type clipOptions struct {
	kind        string // "video" (default) or "image"
	contentType string // default video/mp4
	file        string // fixture file name, default video.mp4
	path        string // any other file to upload; overrides file
	trimStart   *int64
	trimEnd     *int64
}

// insertClip creates a clip with a staged upload, the way initiate and
// finalize leave it, and requests its media.
func (f *fixture) insertClip(opts clipOptions) string {
	f.t.Helper()
	if opts.kind == "" {
		opts.kind = "video"
	}
	if opts.contentType == "" {
		opts.contentType = "video/mp4"
	}
	if opts.file == "" {
		opts.file = "video.mp4"
	}
	id := httpx.NewUUID()
	_, err := f.pool.Exec(f.ctx, `
		insert into clip (id, author_id, title, media_kind, status, source_content_type, trim_start_ms, trim_end_ms)
		values ($1, $2, 'clip', $3, 'processing', $4, $5, $6)`,
		id, f.user.ID, opts.kind, opts.contentType, opts.trimStart, opts.trimEnd)
	testutil.NoError(f.t, err)
	path := filepath.Join(f.files, opts.file)
	if opts.path != "" {
		path = opts.path
	}
	key := "uploads/" + id + "/" + httpx.NewUUID() + "/source" + filepath.Ext(opts.file)
	size, err := f.storage.Clips.UploadFromFile(path, key)
	testutil.NoError(f.t, err)
	_, err = f.pool.Exec(f.ctx, `
		insert into upload_ticket (owner_id, target_id, storage_key, content_type, expected_bytes, expires_at, used_at)
		values ($1, $2, $3, $4, $5, now() + interval '1 hour', now())`,
		f.user.ID, id, key, opts.contentType, size)
	testutil.NoError(f.t, err)
	ok, err := clips.RequestMedia(f.ctx, f.pool, id, clips.MediaOptions{})
	if err != nil || !ok {
		f.t.Fatalf("request clip media: %v %v", ok, err)
	}
	return id
}

// clipState is the part of a clip row the tests check.
type clipState struct {
	Status             string
	FailureReason      *string
	SourceKey          *string
	SourceContentType  *string
	WaveformKey        *string
	CutKey             *string
	ThumbKey           *string
	ThumbBlurHash      *string
	ThumbFailedAt      *time.Time
	DurationMs         *int64
	Width, Height      *int
	SourceFPS          *int
	EncodeProgress     int
	EncodeStage        *string
	EncodeRunID        *string
	EncodeRequestID    *string
	EncodeAttempt      int
	EncodeFingerprint  *string
	EncodeGeneration   int
	EncodeFailedGen    *int
	PublishedAt        *time.Time
	EncodeRunAfter     *time.Time
	Renditions         []string
	RenditionKeys      []string
	UploadTicketsCount int
}

func (f *fixture) state(id string) clipState {
	f.t.Helper()
	var s clipState
	err := f.pool.QueryRow(f.ctx, `
		select status, failure_reason, source_key, source_content_type, waveform_key, cut_key, thumb_key,
			thumb_blur_hash, thumb_failed_at, duration_ms, width, height, source_fps, encode_progress,
			encode_stage, encode_run_id::text, encode_request_id::text, encode_attempt, encode_fingerprint,
			encode_generation, encode_failed_generation, published_at, encode_run_after,
			array(select name from clip_rendition r where r.clip_id = c.id order by name),
			array(select storage_key from clip_rendition r where r.clip_id = c.id order by name),
			(select count(*) from upload_ticket u where u.target_id = c.id)
		from clip c where id = $1`, id).Scan(
		&s.Status, &s.FailureReason, &s.SourceKey, &s.SourceContentType, &s.WaveformKey, &s.CutKey, &s.ThumbKey,
		&s.ThumbBlurHash, &s.ThumbFailedAt, &s.DurationMs, &s.Width, &s.Height, &s.SourceFPS, &s.EncodeProgress,
		&s.EncodeStage, &s.EncodeRunID, &s.EncodeRequestID, &s.EncodeAttempt, &s.EncodeFingerprint,
		&s.EncodeGeneration, &s.EncodeFailedGen, &s.PublishedAt, &s.EncodeRunAfter,
		&s.Renditions, &s.RenditionKeys, &s.UploadTicketsCount)
	testutil.NoError(f.t, err)
	return s
}

func (f *fixture) waitState(id string, match func(clipState) bool) clipState {
	f.t.Helper()
	var s clipState
	testutil.Eventually(f.t, time.Minute, "clip "+id+" to settle", func() (bool, string) {
		s = f.state(id)
		return match(s), fmt.Sprintf("%s, attempt %d, generation %d", s.Status, s.EncodeAttempt, s.EncodeGeneration)
	})
	return s
}

// waitIdle waits until the clip has no request and no lease.
func (f *fixture) waitIdle(id string) clipState {
	f.t.Helper()
	return f.waitState(id, func(s clipState) bool { return s.EncodeRequestID == nil && s.EncodeRunID == nil })
}

// Check that failed attempts schedule a retry, then advance the deadline
// in the database so tests need not wait for each backoff.
func (f *fixture) runToFailure(q *Queue, id string) clipState {
	f.t.Helper()
	for attempt := 1; ; attempt++ {
		s := f.waitState(id, func(s clipState) bool {
			return s.EncodeRunID == nil && s.EncodeAttempt == attempt && s.FailureReason != nil
		})
		if attempt == MaxAttempts {
			if s.Status != "failed" || s.EncodeRequestID != nil || deref(s.EncodeFailedGen) != 1 || s.UploadTicketsCount != 1 {
				f.t.Fatalf("final attempt must leave a failed clip and its staged upload: %+v", s)
			}
			return s
		}
		if s.Status != "processing" || s.EncodeRequestID == nil || s.EncodeRunAfter == nil {
			f.t.Fatalf("no retry after attempt %d: %+v", attempt, s)
		}
		if wait := time.Until(*s.EncodeRunAfter); wait < time.Duration(attempt)*30*time.Second-5*time.Second {
			f.t.Errorf("attempt %d retries in %v", attempt, wait)
		}
		testutil.Exec(f.t, f.pool, `update clip set encode_run_after = now() where id = $1`, id)
		q.Wake()
	}
}

func (f *fixture) exists(store *storage.Store, key string) bool {
	f.t.Helper()
	ok, err := store.Exists(key)
	testutil.NoError(f.t, err)
	return ok
}

// storedFiles lists every file under the clip's folder in both stores.
func (f *fixture) storedFiles(id string) map[string]bool {
	f.t.Helper()
	out := map[string]bool{}
	dir := storage.ClipAssetDir(id)
	for _, store := range []*storage.Store{f.storage.Clips, f.storage.Thumbnails} {
		for _, path := range testutil.FilesUnder(f.t, store.Root(), dir) {
			rel, err := filepath.Rel(store.Root(), path)
			testutil.NoError(f.t, err)
			out[filepath.ToSlash(rel)] = true
		}
	}
	return out
}

// drainDeletions runs the deletion worker until no intent is due.
func (f *fixture) drainDeletions() {
	f.t.Helper()
	testutil.NoError(f.t, f.storage.Deletions.Start(f.ctx))
	defer f.storage.Deletions.Stop()
	f.storage.Deletions.Wake()
	testutil.Eventually(f.t, 30*time.Second, "due deletions to drain", func() (bool, string) {
		due := testutil.Value[int](f.t, f.pool, `select count(*) from storage_deletion where next_attempt_at <= now()`)
		return due == 0, fmt.Sprintf("%d outstanding", due)
	})
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func hasPrefix(p *string, prefix string) bool { return p != nil && strings.HasPrefix(*p, prefix) }
