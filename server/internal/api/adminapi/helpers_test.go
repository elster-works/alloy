package adminapi_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/api/adminapi"
	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/games/gamestest"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/ml"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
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
	testutil.Site
	sgdb     *gamestest.SteamGridDB
	deps     adminapi.API
	storage  *storage.Storage
	admin    *testutil.Client
	user     *testutil.Client
	adminID  string
	lockout  atomic.Pointer[func(config.SignInMethods) error]
	locked   atomic.Bool
	lockRuns atomic.Int32
	hookRuns atomic.Int32
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	cfg, st, tools := mediatest.Setup(t, pool, nil)
	f := &fixture{storage: st, sgdb: gamestest.NewSteamGridDB(t)}
	catalog := games.New(games.Options{
		Pool: pool,
		SteamGridDB: games.NewClient(games.ClientOptions{
			APIKey:  "test-key",
			BaseURL: f.sgdb.URL + "/api/v2",
		}),
		BlurHash: func(context.Context, string) (string, error) { return testBlurHash, nil },
		Storage:  st,
		Logger:   logx.Discard(),
	})
	t.Cleanup(catalog.Close)

	var adminAccess sync.Mutex
	f.deps = adminapi.API{
		Clips:           clips.NewStore(pool),
		Config:          cfg,
		Sessions:        testutil.Sessions(pool),
		Games:           catalog,
		Media:           tools,
		Classifier:      ml.NewClient(ml.Options{}),
		Logger:          logx.Discard(),
		Version:         testVersion,
		PublicServerURL: "https://funkbild.example",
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
		PublicAuthConfig: identity.New(identity.Options{Settings: cfg}).PublicAuthConfig,
		TempDir:          t.TempDir(),
	}
	router := httpx.NewRouter("/api/v1")
	f.deps.Register(router)

	f.Site = testutil.ServeSite(t, pool, httpx.PrivateByDefault(f.deps.Sessions.Attach(router)))
	admin, client := f.NewUser(testutil.UserOptions{Role: "admin"})
	f.adminID, f.admin = admin.ID, client
	_, f.user = f.NewUser(testutil.UserOptions{})
	return f
}

// setLockout makes the lockout check run check.
func (f *fixture) setLockout(check func(config.SignInMethods) error) {
	f.lockout.Store(&check)
}

// insertGame adds a game row and returns its id. steamgriddbID 0 makes a
// custom game.
func (f *fixture) insertGame(name, slug string, steamgriddbID int32) string {
	f.T.Helper()
	var sgdb *int32
	source := games.SourceCustom
	if steamgriddbID != 0 {
		sgdb, source = &steamgriddbID, games.SourceSteamGridDB
	}
	return testutil.Value[string](f.T, f.Pool,
		`insert into game (steamgriddb_id, source, name, name_key, slug, refresh_after)
		 values ($1, $2, $3, $4, $5, now() + interval '30 days') returning id::text`,
		sgdb, source, name, *games.NameKey(&name), slug)
}

// insertClip adds a clip by authorID and returns its id.
func (f *fixture) insertClip(authorID string, gameID *string, status, privacy string, thumbKey *string) string {
	f.T.Helper()
	return testutil.Value[string](f.T, f.Pool,
		`insert into clip (author_id, title, game_id, status, privacy, thumb_key)
		 values ($1, 'clip', $2, $3, $4, $5) returning id::text`,
		authorID, gameID, status, privacy, thumbKey)
}

// pendingDeletion reports whether the ledger holds an intent for key, and
// whether it is a pre-write reservation.
func (f *fixture) pendingDeletion(key string) (found bool, sourceType string) {
	f.T.Helper()
	err := f.Pool.QueryRow(context.Background(),
		`select source_type from storage_deletion where namespace = 'assets' and storage_key = $1`, key).
		Scan(&sourceType)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ""
	}
	testutil.NoError(f.T, err)
	return true, sourceType
}

func (f *fixture) assetExists(key string) bool {
	f.T.Helper()
	ok, err := f.storage.Assets.Exists(key)
	testutil.NoError(f.T, err)
	return ok
}

// image writes a small real image of the given size through ffmpeg and
// returns its bytes. ext is png, jpg or webp.
func (f *fixture) image(width, height int, ext string) []byte {
	f.T.Helper()
	out := filepath.Join(f.T.TempDir(), "img."+ext)
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i",
		fmt.Sprintf("testsrc=size=%dx%d:rate=1", width, height), "-frames:v", "1"}
	if ext == "webp" {
		args = append(args, "-c:v", "libwebp")
	}
	cmd := exec.Command(f.deps.Media.FFmpeg, append(args, out)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		f.T.Fatalf("make test image: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	testutil.NoError(f.T, err)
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
		testutil.NoError(t, err)
		pw.Write(part.data) //nolint:errcheck
	}
	testutil.NoError(t, w.Close())
	return buf.Bytes(), w.FormDataContentType()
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
