package mediaapi

import (
	"bytes"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const publicURL = "https://funkbild.example"

type fixture struct {
	testutil.Site
	queries *testutil.CountingQuerier
	storage *storage.Storage
	router  *httpx.Router
	logs    *httpxtest.SyncBuffer

	author, disabled                       auth.User
	asAuthor, asOther, asAdmin, asDisabled *testutil.Client
}

// newFixture builds the media routes behind the same middleware the server
// uses, with "require sign-in to browse" set to gated.
func newFixture(t testing.TB, gated bool) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	cfg, st, _ := mediatest.Setup(t, pool, map[string]string{"FUNKBILD_REQUIRE_AUTH_TO_BROWSE": strconv.FormatBool(gated)})
	if cfg.RequireAuthToBrowse() != gated {
		t.Fatalf("RequireAuthToBrowse = %v", cfg.RequireAuthToBrowse())
	}

	queries := &testutil.CountingQuerier{Querier: pool}
	sessions := testutil.Sessions(pool)
	router := httpx.NewRouter("/api/v1")
	API{
		Clips:           clips.NewStore(queries),
		Storage:         st,
		Sessions:        sessions,
		Config:          cfg,
		PublicServerURL: publicURL,
	}.Register(router)

	logs := &httpxtest.SyncBuffer{}
	handler := sessions.Attach(router)
	handler = httpx.PrivateByDefault(handler)
	handler = httpx.SecureHeaders(handler)
	handler = httpx.ObserveWithTimeouts(slog.New(slog.NewTextHandler(logs, nil)), httpx.DefaultTimeouts, handler)

	f := &fixture{Site: testutil.ServeSite(t, pool, handler), queries: queries, storage: st, router: router, logs: logs}
	f.author, f.asAuthor = f.NewUser(testutil.UserOptions{Username: "ann"})
	_, f.asOther = f.NewUser(testutil.UserOptions{})
	_, f.asAdmin = f.NewUser(testutil.UserOptions{Role: "admin"})
	f.disabled, f.asDisabled = f.NewUser(testutil.UserOptions{Status: "disabled"})
	return f
}

// clipRow describes a clip to insert. Zero values give a ready, public video
// by f.author with a source file.
type clipRow struct {
	Author     string
	Title      string
	Privacy    string
	Status     string
	MediaKind  string
	NoSource   bool
	SourceType string
	Cut        bool
	Waveform   bool
	Thumb      bool
}

type seeded struct {
	ID          string
	SourceKey   string
	CutKey      string
	WaveformKey string
	ThumbKey    string
}

func (f *fixture) clip(c clipRow) seeded {
	f.T.Helper()
	if c.Author == "" {
		c.Author = f.author.ID
	}
	if c.Title == "" {
		c.Title = "clip"
	}
	if c.Privacy == "" {
		c.Privacy = clips.PrivacyPublic
	}
	if c.Status == "" {
		c.Status = clips.StatusReady
	}
	if c.MediaKind == "" {
		c.MediaKind = clips.MediaVideo
	}
	if c.SourceType == "" {
		c.SourceType = "video/mp4"
	}
	id := testutil.Value[string](f.T, f.Pool, `select gen_random_uuid()::text`)
	dir := storage.ClipAssetDir(id)
	s := seeded{ID: id}
	var sourceKey, sourceType, cutKey, cutCodecs, waveformKey, thumbKey *string
	if !c.NoSource {
		s.SourceKey = dir + "/source.mp4"
		sourceKey, sourceType = &s.SourceKey, &c.SourceType
	}
	if c.Cut {
		s.CutKey = dir + "/cut-run1.mp4"
		cutKey, cutCodecs = &s.CutKey, new("avc1.640028,mp4a.40.2")
	}
	if c.Waveform {
		s.WaveformKey = dir + "/waveform-run1.m4a"
		waveformKey = &s.WaveformKey
	}
	if c.Thumb {
		s.ThumbKey = dir + "/thumb-run1.jpg"
		thumbKey = &s.ThumbKey
	}
	f.Exec(`
		insert into clip (id, author_id, title, privacy, status, media_kind, source_key,
			source_content_type, cut_key, cut_codecs, waveform_key, thumb_key, published_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now())`,
		id, c.Author, c.Title, c.Privacy, c.Status, c.MediaKind, sourceKey, sourceType,
		cutKey, cutCodecs, waveformKey, thumbKey)
	return s
}

func (f *fixture) rendition(clipID, name string, og bool) string {
	f.T.Helper()
	key := storage.ClipAssetDir(clipID) + "/rendition-" + name + "-run1.mp4"
	f.Exec(`
		insert into clip_rendition (clip_id, name, is_og, height, width, fps, storage_key, codecs, size_bytes)
		values ($1, $2, $3, 720, 1280, 30, $4, 'avc1.64001f', 100)`, clipID, name, og, key)
	return key
}

// put writes an object into a store.
func (f *fixture) put(store *storage.Store, key string, body []byte) {
	f.T.Helper()
	if _, err := store.Put(key, bytes.NewReader(body)); err != nil {
		f.T.Fatalf("put %s: %v", key, err)
	}
}

// pattern is deterministic content whose every window differs, so a wrong
// range offset cannot pass by accident.
func pattern(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i*7 + i/251)
	}
	return out
}

// statements runs fn and returns how many SQL statements the clip store sent.
func (f *fixture) statements(fn func()) int64 {
	before := f.queries.Count.Load()
	fn()
	return f.queries.Count.Load() - before
}

// waitForAccessLog waits until the access log has a line for path, which
// Observe writes after the handler returned.
func (f *fixture) waitForAccessLog(path string, count int) string {
	f.T.Helper()
	var logs string
	testutil.Eventually(f.T, 5*time.Second, "access log for "+path, func() (bool, string) {
		logs = f.logs.String()
		return strings.Count(logs, "path="+path+" ") >= count, logs
	})
	return logs
}
