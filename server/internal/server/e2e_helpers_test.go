package server_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/server"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// End-to-end fixtures: the whole app on a test database, temp-dir storage
// and the real ffmpeg, driven over HTTP the way the web client drives it.

const (
	e2ePublicURL  = "http://localhost:2552"
	e2eSetupToken = "e2e-setup-token-0123456789abcdef0123"
	// e2eTiers is the smallest ladder the config allows: two 144p tiers
	// that differ in frame rate, the first of them the link-preview tier
	// the webhook announcement needs.
	e2eTiers = `[{"height":144,"maxFps":10,"maxrateKbps":300,"og":true},{"height":144,"maxFps":5,"maxrateKbps":200}]`
)

// e2e is one running app and the handle the tests drive it through.
type e2e struct {
	app    *server.App
	base   *testutil.Client
	nextIP atomic.Int32
	close  func() // can also run before cleanup
}

// newE2E builds and starts the whole app. Requests come from 127.0.0.1,
// which is a trusted proxy, so every browser can claim its own address in
// X-Forwarded-For and the per-IP auth buckets stay per user.
func newE2E(t *testing.T, overrides map[string]string) *e2e {
	t.Helper()
	return startE2E(t, testutil.DatabaseURL(t), overrides)
}

func startE2E(t *testing.T, databaseURL string, overrides map[string]string) *e2e {
	t.Helper()
	testutil.FFmpegTools(t)
	return startTestApp(t, databaseURL, map[string]string{
		"WEB_DIST_DIR":             webDist(t),
		"FUNKBILD_SETUP_TOKEN":     e2eSetupToken,
		"FUNKBILD_TRANSCODE_TIERS": e2eTiers,
		"FUNKBILD_TRUSTED_PROXIES": "127.0.0.1,::1",
		"PUBLIC_SERVER_URL":        e2ePublicURL,
	}, overrides)
}

func startTestApp(t *testing.T, databaseURL string, overrides ...map[string]string) *e2e {
	t.Helper()
	vars := map[string]string{"FUNKBILD_REQUIRE_AUTH_TO_BROWSE": "false"}
	for _, layer := range overrides {
		maps.Copy(vars, layer)
	}
	e := testutil.Env(t, databaseURL, vars)
	t.Cleanup(server.SetSteamGridDBBaseURL(fakeSteamGridDB(t)))
	app, err := server.New(context.Background(), e, logx.Discard())
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	x := &e2e{app: app, close: sync.OnceFunc(app.Close)}
	t.Cleanup(x.close)
	if err := app.Start(context.Background()); err != nil {
		t.Fatalf("start app: %v", err)
	}
	x.base = testutil.Serve(t, app.Handler())
	return x
}

// browser is a fresh anonymous browser with its own cookie jar and client
// address.
func (x *e2e) browser() *testutil.Client {
	c := x.base.NewBrowser()
	n := x.nextIP.Add(1)
	c.Header.Set("X-Forwarded-For", fmt.Sprintf("10.9.%d.%d", n/250, n%250+1))
	return c
}

// webShell is a minimal web build: the markers the server rewrites and
// nothing else.
const webShell = `<!doctype html>
<html><head>
<!-- funkbild:head --><title>Funkbild</title><meta property="og:title" content="Funkbild" /><!-- /funkbild:head -->
<script nonce="__FUNKBILD_CSP_NONCE__">/* theme */</script>
</head><body><div id="root"></div>
<!-- funkbild:bootstrap --><script type="module" src="/assets/app.js"></script>
</body></html>
`

func webDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	testutil.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	testutil.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte(webShell), 0o644))
	testutil.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log(1)"), 0o644))
	return dir
}

// fakeSteamGridDB answers every SteamGridDB call with an empty success, so
// the app never reaches the real service.
func fakeSteamGridDB(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"success":true,"data":[]}`) //nolint:errcheck
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Media inputs, generated once per test binary.

var (
	inputsOnce sync.Once
	inputsDir  string
	inputsErr  error
)

// inputs returns a directory holding video.mp4 (3 s, 256x144, 10 fps,
// H.264 + AAC) and shot.png (96x64).
func inputs(t *testing.T) string {
	t.Helper()
	testutil.FFmpegTools(t)
	inputsOnce.Do(func() {
		inputsDir, inputsErr = os.MkdirTemp("", "funkbild-e2e-inputs-")
		if inputsErr != nil {
			return
		}
		runs := [][]string{
			{"-f", "lavfi", "-i", "testsrc=size=256x144:rate=10:duration=3",
				"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", "video.mp4"},
			// PQ-tagged H.264 keeps the upload preview playable in Chromium.
			{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=10:duration=6",
				"-vf", "setparams=color_trc=smpte2084:color_primaries=bt2020:colorspace=bt2020nc",
				"-c:v", "libx264", "pq.mp4"},
			{"-f", "lavfi", "-i", "testsrc=size=96x64:rate=1:duration=1", "-frames:v", "1", "shot.png"},
		}
		for _, args := range runs {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
			cmd.Dir = inputsDir
			out, err := cmd.CombinedOutput()
			cancel()
			if err != nil {
				inputsErr = fmt.Errorf("ffmpeg %v: %v\n%s", args, err, out)
				return
			}
		}
	})
	if inputsErr != nil {
		t.Fatalf("generate media inputs: %v", inputsErr)
	}
	return inputsDir
}

func readInput(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(inputs(t), name))
	testutil.NoError(t, err)
	return data
}

func TestMain(m *testing.M) {
	code := m.Run()
	if inputsDir != "" {
		os.RemoveAll(inputsDir)
	}
	os.Exit(code)
}

// Wire shapes the tests read. Only the fields they look at.

type rendition struct {
	Name    string `json:"name"`
	Fps     int    `json:"fps"`
	Version string `json:"version"`
}

type clipBody struct {
	ID                  string      `json:"id"`
	MediaKind           string      `json:"mediaKind"`
	Status              string      `json:"status"`
	Privacy             string      `json:"privacy"`
	FailureReason       *string     `json:"failureReason"`
	EncodeActive        bool        `json:"encodeActive"`
	EncodeProgress      int         `json:"encodeProgress"`
	PlaybackContentType string      `json:"playbackContentType"`
	SourceVersion       *string     `json:"sourceVersion"`
	SourceSizeBytes     *int64      `json:"sourceSizeBytes"`
	WaveformVersion     *string     `json:"waveformVersion"`
	ThumbVersion        *string     `json:"thumbVersion"`
	Renditions          []rendition `json:"renditions"`
	DurationMs          *int64      `json:"durationMs"`
	Width               *int        `json:"width"`
	Height              *int        `json:"height"`
	TrimStartMs         *int64      `json:"trimStartMs"`
	TrimEndMs           *int64      `json:"trimEndMs"`
	ViewCount           int64       `json:"viewCount"`
	PublishedAt         *string     `json:"publishedAt"`
	GameID              *string     `json:"gameId"`
	Tags                []string    `json:"tags"`
}

func (c clipBody) state() string {
	reason := ""
	if c.FailureReason != nil {
		reason = " failure=" + *c.FailureReason
	}
	return fmt.Sprintf("status=%s encodeActive=%v progress=%d renditions=%d%s",
		c.Status, c.EncodeActive, c.EncodeProgress, len(c.Renditions), reason)
}

func (c clipBody) rendition(name string) (rendition, bool) {
	for _, r := range c.Renditions {
		if r.Name == name {
			return r, true
		}
	}
	return rendition{}, false
}

// listIDs GETs a list operation and returns the item ids.
func listIDs(t *testing.T, c *testutil.Client, path, operationID string) []string {
	t.Helper()
	res := spectest.Check(t, c.Get(path).Expect(t, 200), operationID)
	return testutil.ItemIDs(t, res)
}

func (x *e2e) clipFiles(t *testing.T, clipID string) []string {
	st := x.app.Env.Storage
	return storedFiles(t, clipID, st.ClipsPath, st.ThumbnailsPath)
}

func (x *e2e) userFiles(t *testing.T, userID string) []string {
	return storedFiles(t, userID, x.app.Env.Storage.AssetsPath)
}

func storedFiles(t *testing.T, id string, roots ...string) []string {
	t.Helper()
	var out []string
	for _, root := range roots {
		for _, path := range testutil.FilesUnder(t, root, "") {
			if strings.Contains(path, id) {
				out = append(out, strings.TrimPrefix(path, root))
			}
		}
	}
	return out
}

// Webhook receiver.

type delivery struct {
	Header http.Header
	Body   []byte
}

type webhookReceiver struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []delivery
	// failEvent is answered 503 with Retry-After: 1 while failures > 0.
	failEvent string
	failures  int
}

// failNext makes the next n deliveries of event fail with a retry hint.
func (w *webhookReceiver) failNext(event string, n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failEvent, w.failures = event, n
}

func newWebhookReceiver(t *testing.T) *webhookReceiver {
	t.Helper()
	w := &webhookReceiver{}
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		w.got = append(w.got, delivery{Header: r.Header.Clone(), Body: body})
		fail := w.failures > 0 && r.Header.Get("X-Funkbild-Event") == w.failEvent
		if fail {
			w.failures--
		}
		w.mu.Unlock()
		if fail {
			rw.Header().Set("Retry-After", "1")
			http.Error(rw, "try again", http.StatusServiceUnavailable)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *webhookReceiver) deliveries() []delivery {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]delivery(nil), w.got...)
}

// byEvent returns the deliveries with X-Funkbild-Event event.
func (w *webhookReceiver) byEvent(event string) []delivery {
	var out []delivery
	for _, d := range w.deliveries() {
		if d.Header.Get("X-Funkbild-Event") == event {
			out = append(out, d)
		}
	}
	return out
}

func signatureOf(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
