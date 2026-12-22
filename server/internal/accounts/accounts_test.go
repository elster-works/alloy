package accounts

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/imageupload"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestArchiveEntryName(t *testing.T) {
	cases := []struct{ id, title, contentType, want string }{
		{"id1", "  My clip  ", "video/mp4", "My clip.mp4"},
		{"id2", `a/b\c`, "image/png", "a-b-c.png"},
		{"id3", `x??*:y`, "image/jpeg", "x-y.jpg"},
		{"id4", `"<quoted>"|`, "image/webp", "-quoted-.webp"},
		{"id5", "   ", "video/mp4", "id5.mp4"},
		{"id6", "100% fun", "application/octet-stream", "100- fun.bin"},
		{"id7", "émoji 🎮", "", "émoji 🎮.bin"},
	}
	for _, tc := range cases {
		if got := ArchiveEntryName(tc.id, tc.title, tc.contentType); got != tc.want {
			t.Errorf("ArchiveEntryName(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestParseThemeInput(t *testing.T) {
	input, err := ParseThemeInput([]byte(`{"name":" N ","guided":false,"extra":1,
		"variants":[{"id":"a","name":"  V ","appearance":"light","colors":{"text":"#000000","background":"#ffffff"}}]}`), "request body")
	testutil.NoError(t, err)
	if input.Name != "N" || *input.Variants[0].Name != "V" || *input.Variants[0].Colors.Text != "#000000" {
		t.Fatalf("parsed %+v", input)
	}
	for _, body := range []string{
		`{"name":"N","variants":[{"id":"a","name":null,"appearance":"light","colors":{}}]}`,               // guided missing
		`{"name":"N","guided":true,"variants":[{"id":"a","appearance":"light","colors":{}}]}`,             // name missing
		`{"name":"N","guided":true,"variants":[{"id":"a","name":"","appearance":"light","colors":{}}]}`,   // empty name
		`{"name":"N","guided":true,"variants":[{"id":"A","name":null,"appearance":"light","colors":{}}]}`, // bad id
		`{"name":"N","guided":true,"variants":[{"id":"a","name":null,"appearance":"dim","colors":{}}]}`,   // bad appearance
		`{"name":"N","guided":true,"variants":[{"id":"a","name":null,"appearance":"dark","colors":{"text":null}}]}`,
		`{"name":"` + strings.Repeat("x", 49) + `","guided":true,"variants":[{"id":"a","name":null,"appearance":"dark","colors":{}}]}`,
		`{"name":5}`,
	} {
		if _, err := ParseThemeInput([]byte(body), "request body"); err == nil {
			t.Errorf("accepted %s", body)
		}
	}

	// Name limits count code points.
	themed := func(name, variant string) []byte {
		return []byte(`{"name":"` + name + `","guided":true,"variants":[{"id":"a","name":"` + variant + `","appearance":"dark","colors":{}}]}`)
	}
	emoji := func(n int) string { return strings.Repeat("😀", n) }
	if _, err := ParseThemeInput(themed(emoji(48), emoji(32)), "request body"); err != nil {
		t.Errorf("names at the limit: %v", err)
	}
	for _, body := range [][]byte{themed(emoji(49), "V"), themed("N", emoji(33))} {
		if _, err := ParseThemeInput(body, "request body"); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

// ---- Database-backed tests ----

type domainFixture struct {
	pool     *pgxpool.Pool
	storage  *storage.Storage
	accounts *Service
}

func newDomainFixture(t *testing.T, avatars *oidc.AvatarFetcher) *domainFixture {
	t.Helper()
	testutil.RequireTool(t, "ffmpeg")
	pool := testutil.DB(t)
	cfg, store, tools := mediatest.Setup(t, pool, nil)
	sessions := testutil.Sessions(pool)
	id := identity.New(identity.Options{Pool: pool, Settings: cfg, Sessions: sessions, Log: logx.Discard()})
	return &domainFixture{
		pool:    pool,
		storage: store,
		accounts: New(Options{
			Pool: pool, Settings: cfg, Storage: store, Media: tools, Identity: id,
			Avatars: avatars, TempDir: t.TempDir(), Log: logx.Discard(),
		}),
	}
}

func pngData(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	testutil.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func (f *domainFixture) userImage(t *testing.T, userID string) *string {
	t.Helper()
	return testutil.Value[*string](t, f.pool, `select image from "user" where id = $1`, userID)
}

func TestSyncOAuthAvatar(t *testing.T) {
	data := pngData(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/avatar.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(data) //nolint:errcheck
		case "/partial":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", "4096")
			w.Write(data[:20])
		case "/gif":
			w.Header().Set("Content-Type", "image/gif")
			w.Write([]byte("GIF89a....")) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Private addresses allowed, since the test server is on loopback.
	f := newDomainFixture(t, oidc.NewAvatarFetcher(true))
	ctx := context.Background()

	user := testutil.CreateUser(t, f.pool, testutil.UserOptions{})
	testutil.NoError(t, f.accounts.syncOAuthAvatar(ctx, user.ID, server.URL+"/avatar.png"))
	image := f.userImage(t, user.ID)
	if image == nil || !strings.HasPrefix(*image, storage.UserAssetPathPrefix) {
		t.Fatalf("avatar not set: %v", image)
	}

	// An account with an avatar is left alone, without a download.
	before := hits.Load()
	testutil.NoError(t, f.accounts.syncOAuthAvatar(ctx, user.ID, server.URL+"/avatar.png"))
	if hits.Load() != before || *f.userImage(t, user.ID) != *image {
		t.Fatal("existing avatar replaced")
	}

	// An unsupported image is skipped; a failed download is an error the
	// syncer only logs.
	other := testutil.CreateUser(t, f.pool, testutil.UserOptions{})
	if err := f.accounts.syncOAuthAvatar(ctx, other.ID, server.URL+"/gif"); err != nil {
		t.Fatalf("unsupported avatar: %v", err)
	}
	if err := f.accounts.syncOAuthAvatar(ctx, other.ID, server.URL+"/partial"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial avatar: %v", err)
	}
	var warnings bytes.Buffer
	f.accounts.deps.Log = logx.NewWriter(&warnings, false)
	f.accounts.SyncAvatar(ctx, other.ID, server.URL+"/missing")
	if !strings.Contains(warnings.String(), other.ID) || !strings.Contains(warnings.String(), "avatar sync failed") {
		t.Fatalf("failed avatar not reported for this account: %s", warnings.String())
	}
	if f.userImage(t, other.ID) != nil {
		t.Fatal("avatar set from a failed sync")
	}

	// The guarded fetcher refuses loopback.
	guarded := newDomainFixture(t, oidc.NewAvatarFetcher(false))
	third := testutil.CreateUser(t, guarded.pool, testutil.UserOptions{})
	before = hits.Load()
	if err := guarded.accounts.syncOAuthAvatar(ctx, third.ID, server.URL+"/avatar.png"); err != nil {
		t.Fatalf("non-public address: %v", err)
	}
	if hits.Load() != before || guarded.userImage(t, third.ID) != nil {
		t.Fatal("guarded fetcher reached loopback")
	}
	for _, dir := range []string{f.accounts.deps.TempDir, guarded.accounts.deps.TempDir} {
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Errorf("avatar temporary files: %v, %v", files, err)
		}
	}
}

// A conditional upload whose expectation went stale stores nothing on the
// row and queues its own object.
func TestUploadUserAssetConditionalRejection(t *testing.T) {
	f := newDomainFixture(t, nil)
	ctx := context.Background()
	user := testutil.CreateUser(t, f.pool, testutil.UserOptions{})
	data := pngData(t)
	path := t.TempDir() + "/a.png"
	testutil.NoError(t, os.WriteFile(path, data, 0600))
	image := &imageupload.File{Path: path, Size: int64(len(data)), ContentType: media.ContentTypePNG}

	rev := testutil.Value[string](t, f.pool, `select updated_at::text from "user" where id = $1`, user.ID)
	cases := []struct {
		actual   *string
		expected assetExpectation
	}{
		{nil, assetExpectation{Revision: "stale"}},
		{nil, assetExpectation{Revision: rev, CurrentURL: new("")}},
		{new("/current"), assetExpectation{Revision: rev}},
		{new("/current"), assetExpectation{Revision: rev, CurrentURL: new("/other")}},
	}
	for _, tc := range cases {
		testutil.Exec(t, f.pool, `update "user" set image=$2 where id=$1`, user.ID, tc.actual)
		got, err := f.accounts.uploadUserAsset(ctx, user.ID, storage.AssetAvatar, image, &tc.expected)
		testutil.NoError(t, err)
		if !reflect.DeepEqual(got.Image, tc.actual) || !reflect.DeepEqual(f.userImage(t, user.ID), tc.actual) {
			t.Fatalf("stale upload landed: %+v", tc)
		}
	}
	queued := testutil.Value[int](t, f.pool, `select count(*) from storage_deletion where namespace = 'assets'
		and next_attempt_at <= now() and reason = 'conditional user asset upload rejected' and source_type = $1`, storage.SourcePrewrite)
	if queued != len(cases) {
		t.Fatalf("queued %d rejected objects, want %d", queued, len(cases))
	}
	got, err := f.accounts.uploadUserAsset(ctx, user.ID, storage.AssetAvatar, image, &assetExpectation{Revision: rev, CurrentURL: new("/current")})
	testutil.NoError(t, err)
	if got.Image == nil || !strings.HasPrefix(*got.Image, storage.UserAssetPathPrefix) {
		t.Fatalf("matching upload did not land: %+v", got)
	}
}

// failingWriter fails once more than limit bytes were written, like a
// response whose client went away.
type failingWriter struct {
	limit, written int
}

var errClientGone = errors.New("client gone")

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.written+len(p) > w.limit {
		return 0, errClientGone
	}
	w.written += len(p)
	return len(p), nil
}

func TestWriteClipsArchiveStops(t *testing.T) {
	f := newDomainFixture(t, nil)
	ctx := context.Background()
	user := testutil.CreateUser(t, f.pool, testutil.UserOptions{})
	for i := range 3 {
		var id string
		testutil.NoError(t, f.pool.QueryRow(ctx,
			`insert into clip (author_id, title, created_at) values ($1, 'c', now() + make_interval(secs => $2)) returning id`,
			user.ID, i).Scan(&id))
		key := storage.ClipAssetDir(id) + "/source.mp4"
		if _, err := f.storage.Clips.Put(key, bytes.NewReader(bytes.Repeat([]byte{byte(i)}, 100_000))); err != nil {
			t.Fatal(err)
		}
		testutil.Exec(t, f.pool, `update clip set source_key = $2, source_content_type = 'video/mp4' where id = $1`, id, key)
	}

	var full bytes.Buffer
	testutil.NoError(t, f.accounts.WriteClipsArchive(ctx, user.ID, &full))
	w := &failingWriter{limit: 150_000}
	if err := f.accounts.WriteClipsArchive(ctx, user.ID, w); !errors.Is(err, errClientGone) {
		t.Fatalf("failed write: %v", err)
	}
	if w.written >= full.Len() {
		t.Fatal("archive kept going after the client left")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.accounts.WriteClipsArchive(cancelled, user.ID, io.Discard); err == nil {
		t.Fatal("cancelled archive did not stop")
	}
}
