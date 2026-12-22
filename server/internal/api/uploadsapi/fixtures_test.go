package uploadsapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clipops/clipopstest"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

type fixture struct {
	testutil.Site
	cfg       *config.Store
	storage   *storage.Storage
	uploads   *uploads.Service
	media     *clipopstest.Media
	deletions *identity.DeletionState
	tools     *media.Tools
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DBWithLimit(t, 16)
	cfg, st, tools := mediatest.Setup(t, pool, nil)
	gameService := games.New(games.Options{Pool: pool, Logger: logx.Discard()})
	t.Cleanup(gameService.Close)
	fm := &clipopstest.Media{}
	deletions := identity.NewDeletionState()
	svc := uploads.New(uploads.Options{
		Pool:      pool,
		Storage:   st,
		Config:    cfg,
		Games:     gameService,
		Hub:       clips.NewHub(pool, logx.Discard()),
		Tools:     tools,
		Media:     fm,
		Deletions: deletions,
		Logger:    logx.Discard(),
	})
	t.Cleanup(svc.Stop)
	sessions := testutil.Sessions(pool)
	router := httpx.NewRouter("/api/v1")
	API{Sessions: sessions, Uploads: svc}.Register(router)
	return &fixture{
		cfg:       cfg,
		storage:   st,
		uploads:   svc,
		media:     fm,
		deletions: deletions,
		tools:     tools,
		Site:      testutil.ServeSite(t, pool, sessions.Attach(router)),
	}
}

func (f *fixture) setQuota(userID string, quota int64) {
	f.T.Helper()
	f.Exec(`update "user" set storage_quota_mode = 'limit', storage_quota_bytes = $2 where id = $1`, userID, quota)
}

func (f *fixture) clipStatus(clipID string) string {
	f.T.Helper()
	var status string
	err := f.Pool.QueryRow(context.Background(), `select status from clip where id = $1`, clipID).Scan(&status)
	if db.IsNoRows(err) {
		return ""
	}
	testutil.NoError(f.T, err)
	return status
}

func (f *fixture) ticket(clipID string) *uploads.Ticket {
	f.T.Helper()
	ticket, err := uploads.SelectVideoTicket(context.Background(), f.Pool, clipID, "")
	testutil.NoError(f.T, err)
	return ticket
}

// waitDeletions starts the deletion worker and waits until the ledger has
// nothing due.
func (f *fixture) waitDeletions() {
	f.T.Helper()
	ctx := context.Background()
	testutil.NoError(f.T, f.storage.Deletions.Start(ctx))
	f.storage.Deletions.Wake()
	testutil.Eventually(f.T, 15*time.Second, "due deletions to drain", func() (bool, string) {
		n := testutil.Value[int](f.T, f.Pool, `select count(*) from storage_deletion where next_attempt_at <= now()`)
		return n == 0, strconv.Itoa(n) + " outstanding"
	})
}

func checkOperation(t testing.TB, id string) func(*testutil.Response, int, string) *testutil.Response {
	return func(res *testutil.Response, status int, code string) *testutil.Response {
		t.Helper()
		if code != "" {
			return spectest.CheckError(t, res, id, status, code)
		}
		return spectest.Check(t, res.Expect(t, status), id)
	}
}

type createBody map[string]any

func videoBody(size int64) createBody {
	return createBody{"contentType": "video/mp4", "sizeBytes": size, "title": "  My clip  "}
}

// create sends createClip and returns the response.
func create(t *testing.T, c *testutil.Client, body createBody) *testutil.Response {
	t.Helper()
	return c.Do("POST", "/api/v1/clips", map[string]any(body))
}

// createOK creates a clip and returns its id.
func createOK(t *testing.T, c *testutil.Client, body createBody) string {
	t.Helper()
	res := spectest.Check(t, create(t, c, body).Expect(t, http.StatusCreated), "createClip")
	var out struct {
		ClipID string `json:"clipId"`
	}
	res.JSON(t, &out)
	return out.ClipID
}

func putPart(c *testutil.Client, clipID string, part int, body any) *testutil.Response {
	return c.Do("PUT", "/api/v1/clips/"+clipID+"/upload/parts/"+strconv.Itoa(part), body, "Content-Type", "application/octet-stream")
}

// chunked hides a body's length so the client sends it chunked.
func chunked(data []byte) io.Reader { return io.MultiReader(bytes.NewReader(data)) }

// uploadSmall creates a clip of data's size, sends it as one part and
// completes it.
func uploadSmall(t *testing.T, c *testutil.Client, data []byte) string {
	t.Helper()
	id := createOK(t, c, videoBody(int64(len(data))))
	spectest.Check(t, putPart(c, id, 1, data).Expect(t, http.StatusNoContent), "uploadClipPart")
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, http.StatusNoContent), "completeClipUpload")
	return id
}

// makeMP4 writes a short real MP4 (with the moov atom first) and returns
// its path.
func makeMP4(t *testing.T, dir string, seconds int) string {
	t.Helper()
	testutil.FFmpegTools(t)
	out := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration="+strconv.Itoa(seconds),
		"-f", "lavfi", "-i", "sine=frequency=440:duration="+strconv.Itoa(seconds),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest",
		"-movflags", "+faststart", out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, output)
	}
	return out
}

// padMP4 appends a top-level free box so the file grows to at least size
// bytes and stays a valid MP4.
func padMP4(t *testing.T, path string, size int64) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	testutil.NoError(t, err)
	defer file.Close()
	st, err := file.Stat()
	testutil.NoError(t, err)
	pad := size - st.Size()
	if pad < 8 {
		pad = 8
	}
	var header [8]byte
	binary.BigEndian.PutUint32(header[:4], uint32(pad))
	copy(header[4:], "free")
	if _, err := file.Write(header[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(file, zeroReader{}, pad-8); err != nil {
		t.Fatal(err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// readyClip inserts a ready clip row of author with the given media and
// source key, returning its id.
func (f *fixture) readyClip(authorID, mediaKind, sourceKey, contentType string, durationMs *int32) string {
	f.T.Helper()
	return testutil.Value[string](f.T, f.Pool, `
		insert into clip (author_id, title, privacy, status, media_kind, source_key, source_content_type,
			source_size_bytes, duration_ms, width, height, published_at)
		values ($1, 'ready clip', 'public', 'ready', $2, $3, $4, 100, $5, 320, 240, now())
		returning id`,
		authorID, mediaKind, sourceKey, contentType, durationMs,
	)
}
