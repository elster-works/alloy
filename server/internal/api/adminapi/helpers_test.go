package adminapi_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/api/adminapi"
	"github.com/zekurio/alloy/server/internal/blurhash"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/ml"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/testutil"
)

const testVersion = "0.1.0-test"

// testBlurHash is what the fake URL BlurHash returns.
var testBlurHash = func() string {
	rgba := make([]byte, 4*4*4)
	for i := range rgba {
		rgba[i] = byte(i * 7)
	}
	return blurhash.Encode(rgba, 4, 4, 4, 3)
}()

type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	config   *config.Store
	storage  *storage.Storage
	games    *games.Service
	tools    *media.Tools
	sgdb     *fakeSGDB
	router   *httpx.Router
	deps     adminapi.Deps
	anon     *testutil.Client
	admin    *testutil.Client
	user     *testutil.Client
	adminID  string
	tempDir  string
	lockout  atomic.Pointer[func(config.SignInMethods) error]
	locked   atomic.Bool
	lockRuns atomic.Int32
	hookRuns atomic.Int32
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := &fixture{t: t, pool: testutil.DB(t), sgdb: newFakeSGDB(t), tempDir: t.TempDir()}
	e := testutil.Env(t, "postgres://unused", nil)
	var err error
	if f.config, err = config.Load(ctx, f.pool, e, logx.Discard()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	if f.storage, err = storage.New(e.Storage, f.pool, logx.Discard()); err != nil {
		t.Fatalf("storage: %v", err)
	}
	f.tools = media.NewTools(e.Transcode)
	f.tools.Logger = logx.Discard()
	f.games = games.New(games.Options{
		Pool: f.pool,
		SteamGridDB: games.NewClient(games.ClientOptions{
			APIKey:  "test-key",
			BaseURL: f.sgdb.server.URL,
		}),
		BlurHash: func(context.Context, string) (string, error) { return testBlurHash, nil },
		Deletions: games.DeletionQueueFuncs{
			EnqueueFunc: func(ctx context.Context, tx pgx.Tx, deletions []games.StorageDeletion) error {
				inputs := make([]storage.DeletionInput, len(deletions))
				for i, d := range deletions {
					inputs[i] = storage.DeletionInput{
						Namespace: storage.Namespace(d.Namespace),
						Key:       d.Key,
						Reason:    d.Reason,
						Source:    storage.DeletionSource{Type: d.SourceType, ID: d.SourceID},
					}
				}
				return storage.EnqueueDeletions(ctx, tx, inputs)
			},
			WakeFunc: f.storage.Deletions.Wake,
		},
		Logger: logx.Discard(),
	})
	t.Cleanup(f.games.Close)

	var adminAccess sync.Mutex
	f.deps = adminapi.Deps{
		Pool:            f.pool,
		Config:          f.config,
		Sessions:        testutil.Sessions(f.pool),
		Games:           f.games,
		Storage:         f.storage,
		Media:           f.tools,
		Classifier:      ml.NewClient(ml.Options{}),
		Logger:          logx.Discard(),
		Version:         testVersion,
		PublicServerURL: "https://alloy.example",
		WithAdminAccess: func(ctx context.Context, fn func() error) error {
			adminAccess.Lock()
			defer adminAccess.Unlock()
			f.locked.Store(true)
			defer f.locked.Store(false)
			f.lockRuns.Add(1)
			return fn()
		},
		Lockout: func(ctx context.Context, next config.SignInMethods) error {
			if !f.locked.Load() {
				return errors.New("lockout check ran outside the admin-access lock")
			}
			if check := f.lockout.Load(); check != nil {
				return (*check)(next)
			}
			return nil
		},
		TranscodingHook: func(ctx context.Context, tx pgx.Tx, next config.Transcoding) error {
			f.hookRuns.Add(1)
			return nil
		},
		PublicAuthConfig: func() any { return publicAuthConfig(f.config) },
		TempDir:          f.tempDir,
	}
	api := adminapi.New(f.deps)
	f.router = httpx.NewRouter("/api/v1")
	api.Register(f.router)
	api.RegisterInstanceAuth(f.router)
	spectest.AssertRoutesInSpec(t, f.router.Routes())

	sessions := testutil.Sessions(f.pool)
	f.anon = testutil.Serve(t, httpx.PrivateByDefault(sessions.Attach(f.router)))
	admin := testutil.CreateUser(t, f.pool, testutil.UserOptions{Role: "admin"})
	f.adminID = admin.ID
	f.admin = f.anon.As(testutil.SessionCookie(t, f.pool, admin.ID))
	user := testutil.CreateUser(t, f.pool, testutil.UserOptions{})
	f.user = f.anon.As(testutil.SessionCookie(t, f.pool, user.ID))
	return f
}

// setLockout makes the lockout check run check.
func (f *fixture) setLockout(check func(config.SignInMethods) error) {
	f.lockout.Store(&check)
}

// publicAuthConfig stands in for identity.Service.PublicAuthConfig.
func publicAuthConfig(cfg *config.Store) any {
	appearance := cfg.Appearance()
	return map[string]any{
		"setupRequired":       !cfg.SetupComplete(),
		"openRegistrations":   cfg.OpenRegistrations(),
		"passkeyEnabled":      cfg.PasskeyEnabled(),
		"requireAuthToBrowse": cfg.RequireAuthToBrowse(),
		"oidc":                nil,
		"loginSplash":         appearance.LoginSplash,
		"accentColors":        appearance.AccentColors,
	}
}

func (f *fixture) scalar(dst any, sql string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(dst); err != nil {
		f.t.Fatalf("query %q: %v", sql, err)
	}
}

// insertGame adds a game row and returns its id. steamgriddbID 0 makes a
// custom game.
func (f *fixture) insertGame(name, slug string, steamgriddbID int32) string {
	f.t.Helper()
	var id string
	var sgdb *int32
	source := games.SourceCustom
	if steamgriddbID != 0 {
		sgdb, source = &steamgriddbID, games.SourceSteamGridDB
	}
	f.scalar(&id,
		`insert into game (steamgriddb_id, source, name, slug, refresh_after)
		 values ($1, $2, $3, $4, now() + interval '30 days') returning id::text`,
		sgdb, source, name, slug)
	return id
}

// insertClip adds a clip by authorID and returns its id.
func (f *fixture) insertClip(authorID string, gameID *string, status, privacy string, thumbKey *string) string {
	f.t.Helper()
	var id string
	f.scalar(&id,
		`insert into clip (author_id, title, game_id, status, privacy, thumb_key)
		 values ($1, 'clip', $2, $3, $4, $5) returning id::text`,
		authorID, gameID, status, privacy, thumbKey)
	return id
}

// pendingDeletion reports whether the ledger holds an intent for key, and
// whether it is a pre-write reservation.
func (f *fixture) pendingDeletion(key string) (found bool, sourceType string) {
	f.t.Helper()
	err := f.pool.QueryRow(context.Background(),
		`select source_type from storage_deletion where namespace = 'assets' and storage_key = $1`, key).
		Scan(&sourceType)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ""
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return true, sourceType
}

func (f *fixture) assetExists(key string) bool {
	f.t.Helper()
	ok, err := f.storage.Assets.Exists(key)
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

// image writes a small real image of the given size through ffmpeg and
// returns its bytes. ext is png, jpg or webp.
func (f *fixture) image(width, height int, ext string) []byte {
	f.t.Helper()
	out := filepath.Join(f.t.TempDir(), "img."+ext)
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i",
		fmt.Sprintf("testsrc=size=%dx%d:rate=1", width, height), "-frames:v", "1"}
	if ext == "webp" {
		args = append(args, "-c:v", "libwebp")
	}
	cmd := exec.Command(f.tools.FFmpeg, append(args, out)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("make test image: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

// formPart is one part of a multipart body; a non-empty filename makes it
// a file part.
type formPart struct {
	name, filename, contentType string
	data                        []byte
}

func multipartBody(t *testing.T, parts ...formPart) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range parts {
		header := textproto.MIMEHeader{}
		disposition := fmt.Sprintf(`form-data; name="%s"`, part.name)
		if part.filename != "" {
			disposition += fmt.Sprintf(`; filename="%s"`, part.filename)
		}
		header.Set("Content-Disposition", disposition)
		if part.contentType != "" {
			header.Set("Content-Type", part.contentType)
		}
		pw, err := w.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		pw.Write(part.data) //nolint:errcheck
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

// fakeSGDB is a scripted SteamGridDB.
type fakeSGDB struct {
	server  *httptest.Server
	mu      sync.Mutex
	handler http.HandlerFunc
}

func newFakeSGDB(t *testing.T) *fakeSGDB {
	f := &fakeSGDB{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		handler := f.handler
		f.mu.Unlock()
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSGDB) respond(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body)) //nolint:errcheck
	}
}

// issuePaths returns the issue paths of a validation_failed body.
func issuePaths(t *testing.T, res *testutil.Response) []string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Issues []httpx.Issue `json:"issues"`
			} `json:"details"`
		} `json:"error"`
	}
	res.JSON(t, &body)
	if body.Error.Code != "validation_failed" {
		t.Fatalf("code %q, want validation_failed: %s", body.Error.Code, res.Body)
	}
	paths := make([]string, len(body.Error.Details.Issues))
	for i, issue := range body.Error.Details.Issues {
		paths[i] = issue.Path
	}
	return paths
}

func errorMessage(t *testing.T, res *testutil.Response) string {
	t.Helper()
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	res.JSON(t, &body)
	return body.Error.Message
}

// expectError checks status, code and the spec in one go.
func expectError(t *testing.T, res *testutil.Response, operationID string, status int, code string) *testutil.Response {
	t.Helper()
	res.Expect(t, status)
	if got := res.ErrorCode(); got != code {
		t.Fatalf("%s: code %q, want %q: %s", operationID, got, code, res.Body)
	}
	return spectest.Check(t, res, operationID)
}

// keyOf extracts the storage key from a stored asset URL.
func keyOf(t *testing.T, url *string) string {
	t.Helper()
	if url == nil {
		t.Fatal("asset URL is null")
	}
	rest, ok := bytes.CutPrefix([]byte(*url), []byte(storage.GameAssetPathPrefix))
	if !ok {
		t.Fatalf("asset URL %q is not a stored asset", *url)
	}
	key, _, _ := bytes.Cut(rest, []byte("?"))
	return string(key)
}

// expectBadParam checks a 400 validation_failed whose issues name the path
// parameter param.
func expectBadParam(t *testing.T, res *testutil.Response, operationID, param string) {
	t.Helper()
	expectError(t, res, operationID, http.StatusBadRequest, "validation_failed")
	for _, path := range issuePaths(t, res) {
		if path == param {
			return
		}
	}
	t.Fatalf("%s: issues of %s do not name %q", operationID, res.Body, param)
}
