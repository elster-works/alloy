package meapi_test

import (
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/accounts"
	"github.com/elster-works/funkbild/server/internal/api/meapi"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clipops/clipopstest"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type fixture struct {
	testutil.Site
	config   *config.Store
	storage  *storage.Storage
	identity *identity.Service
	media    clipopstest.Media
}

func newFixture(t *testing.T, envOverrides map[string]string) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	cfg, st, tools := mediatest.Setup(t, pool, envOverrides)
	f := &fixture{config: cfg, storage: st}
	sessions := testutil.Sessions(pool)
	f.identity = identity.New(identity.Options{
		Pool:            pool,
		Settings:        f.config,
		Sessions:        sessions,
		Log:             logx.Discard(),
		PublicServerURL: "http://localhost:2552",
	})
	svc := accounts.New(accounts.Options{
		Pool:     pool,
		Settings: f.config,
		Storage:  f.storage,
		Media:    tools,
		Identity: f.identity,
		Uploads:  clipopstest.NewUploads(pool, f.storage, clips.NewHub(pool, logx.Discard()), &f.media, logx.Discard()),
		TempDir:  t.TempDir(),
		Log:      logx.Discard(),
	})
	router := httpx.NewRouter("/api/v1")
	meapi.API{
		Sessions:   sessions,
		RateLimits: auth.NewRateLimits(sessions),
		Identity:   f.identity,
		Accounts:   svc,
		Clips:      clips.NewStore(pool),
		Log:        logx.Discard(),
	}.Register(router)
	f.Site = testutil.ServeSite(t, pool, sessions.Attach(router))
	return f
}

// insertClip adds a clip row; sourceKey "" leaves it without a source.
func (f *fixture) insertClip(authorID, title, sourceKey, contentType string, size int64, createdAt time.Time) string {
	f.T.Helper()
	var key, ct *string
	if sourceKey != "" {
		key, ct = &sourceKey, &contentType
	}
	return testutil.Value[string](f.T, f.Pool,
		`insert into clip (author_id, title, source_key, source_content_type, source_size_bytes, status, created_at)
		 values ($1, $2, $3, $4, $5, 'ready', $6) returning id`,
		authorID, title, key, ct, size, createdAt,
	)
}

// pendingDeletion reports whether the ledger holds an intent for the object.
func (f *fixture) pendingDeletion(namespace storage.Namespace, key string) bool {
	f.T.Helper()
	return f.Count(`select count(*) from storage_deletion where namespace = $1 and storage_key = $2`,
		string(namespace), key) == 1
}

// assetKey extracts the storage key from a user asset URL.
func assetKey(t *testing.T, url string) string {
	t.Helper()
	key, ok := strings.CutPrefix(url, storage.UserAssetPathPrefix)
	if !ok {
		t.Fatalf("not a user asset URL: %s", url)
	}
	key, _, _ = strings.Cut(key, "?")
	return key
}

// clearedCookies lists the cookies a response clears.
func clearedCookies(res *testutil.Response) map[string]bool {
	out := map[string]bool{}
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 && c.Value == "" {
			out[c.Name] = true
		}
	}
	return out
}
