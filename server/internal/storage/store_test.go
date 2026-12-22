package storage

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(t.TempDir())
	testutil.NoError(t, err)
	return store
}

func TestPathTraversal(t *testing.T) {
	store := newTestStore(t)
	tests := []struct {
		key  string
		want string // "!" means rejected
	}{
		{"aa/bb/file.mp4", "/aa/bb/file.mp4"},
		{"", ""},
		{"a/../b", "/b"},
		{"a/./b", "/a/b"},
		{"..", "!"},
		{"../x", "!"},
		{"a/../../x", "!"},
		{"/etc/passwd", "!"},
		{"\\etc\\passwd", "!"},
		{"a\\..\\..\\x", "!"},
		{"C:/Windows", "!"},
		{"c:/x", "!"},
		{"..\\x", "!"},
		{"a/b/../../..", "!"},
	}
	for _, tt := range tests {
		got, err := store.Path(tt.key)
		if tt.want == "!" {
			if !errors.Is(err, ErrKeyEscapesRoot) {
				t.Errorf("Path(%q) = %q, %v; want ErrKeyEscapesRoot", tt.key, got, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("Path(%q): %v", tt.key, err)
			continue
		}
		if got != store.Root()+tt.want {
			t.Errorf("Path(%q) = %q, want %q", tt.key, got, store.Root()+tt.want)
		}
	}
	// A sibling directory sharing the root's name as a prefix is outside.
	if _, err := store.Path("../" + filepath.Base(store.Root()) + "x/a"); !errors.Is(err, ErrKeyEscapesRoot) {
		t.Errorf("sibling prefix: %v", err)
	}
	// Every operation goes through Path.
	if _, err := store.Put("../escape", strings.NewReader("x")); !errors.Is(err, ErrKeyEscapesRoot) {
		t.Errorf("Put escape: %v", err)
	}
	if _, err := store.Open("../escape"); !errors.Is(err, ErrKeyEscapesRoot) {
		t.Errorf("Open escape: %v", err)
	}
	if err := store.Delete(""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("Delete root: %v", err)
	}
	if err := store.Delete("/etc/hosts"); !errors.Is(err, ErrKeyEscapesRoot) {
		t.Errorf("Delete escape: %v", err)
	}
	if _, err := store.WriteUploadPart("../x", 1, 4, 4, strings.NewReader("abcd")); !errors.Is(err, ErrKeyEscapesRoot) {
		t.Errorf("WriteUploadPart escape: %v", err)
	}
}

func TestPutAtomic(t *testing.T) {
	store := newTestStore(t)
	key := "aa/bb/id/source.mp4"

	size, err := store.Put(key, iotest.OneByteReader(strings.NewReader("first")))
	if err != nil || size != 5 {
		t.Fatalf("Put = %d, %v", size, err)
	}
	full, _ := store.Path(key)
	if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("staging folder left behind: %v", err)
	}

	// A body that fails halfway leaves the previous object intact and no
	// staged file behind.
	failing := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("boom")))
	if _, err := store.Put(key, failing); err == nil {
		t.Fatal("Put with failing body succeeded")
	}
	data, err := os.ReadFile(full)
	if err != nil || string(data) != "first" {
		t.Fatalf("object after failed Put = %q, %v", data, err)
	}
	if _, err := os.Stat(full + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("staging folder left behind after failure: %v", err)
	}

	// A reader holding the old object keeps seeing whole old bytes while it
	// is replaced.
	obj, err := store.Open(key)
	testutil.NoError(t, err)
	defer obj.File.Close()
	payload := bytes.Repeat([]byte("0123456789"), 100_000)
	if n, err := store.Put(key, bytes.NewReader(payload)); err != nil || n != int64(len(payload)) {
		t.Fatalf("replacing object = %d bytes, %v", n, err)
	}
	old, _ := io.ReadAll(obj.File)
	if string(old) != "first" || obj.Size != 5 {
		t.Fatalf("open reader saw %q (size %d)", old, obj.Size)
	}
	data, err = os.ReadFile(full)
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("wrong replacement contents (%d bytes): %v", len(data), err)
	}
}

func TestOpenAndStat(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Open("missing.mp4"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open missing: %v", err)
	}
	if _, err := store.Stat("missing.mp4"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat missing: %v", err)
	}
	if _, err := store.Put("dir/thumb.jpg", strings.NewReader("jpeg")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open("dir"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open directory: %v", err)
	}
	info, err := store.Stat("dir/thumb.jpg")
	if err != nil || info.Size != 4 || info.ContentType != "image/jpeg" || info.ModTime.IsZero() {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	obj, err := store.Open("dir/thumb.jpg")
	testutil.NoError(t, err)
	defer obj.File.Close()
	if obj.Info != info {
		t.Fatalf("Open info %+v != Stat info %+v", obj.Info, info)
	}
	ok, err := store.Exists("dir/thumb.jpg")
	if !ok || err != nil {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
}

func TestContentType(t *testing.T) {
	for path, want := range map[string]string{
		"a/b.MP4":       "video/mp4",
		"a/b.mov":       "video/quicktime",
		"a/b.mkv":       "video/x-matroska",
		"a/b.webm":      "video/webm",
		"a/b.jpeg":      "image/jpeg",
		"a/b.png":       "image/png",
		"a/b.w320.webp": "image/webp",
		"a/.mp4":        "application/octet-stream",
		"a.mp4/file":    "application/octet-stream",
	} {
		if got := ContentType(path); got != want {
			t.Errorf("ContentType(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestDeletePrunesEmptyFolders(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Put("aa/bb/id/a.mp4", strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put("aa/bb/id/b.mp4", strings.NewReader("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteUploadPart("aa/bb/id/a.mp4", 1, 4, 8, strings.NewReader("abcd")); err != nil {
		t.Fatal(err)
	}
	testutil.NoError(t, store.Delete("aa/bb/id/a.mp4"))
	if _, err := os.Stat(store.Root() + "/aa/bb/id/a.mp4.parts"); !os.IsNotExist(err) {
		t.Fatalf("parts not removed: %v", err)
	}
	if _, err := os.Stat(store.Root() + "/aa/bb/id"); err != nil {
		t.Fatalf("non-empty folder pruned: %v", err)
	}
	testutil.NoError(t, store.Delete("aa/bb/id/b.mp4"))
	if _, err := os.Stat(store.Root() + "/aa"); !os.IsNotExist(err) {
		t.Fatalf("empty folders not pruned: %v", err)
	}
	if _, err := os.Stat(store.Root()); err != nil {
		t.Fatalf("root removed: %v", err)
	}
	if err := store.Delete("aa/bb/id/b.mp4"); err != nil {
		t.Fatalf("deleting a missing key: %v", err)
	}
}

func TestList(t *testing.T) {
	store := newTestStore(t)
	for _, key := range []string{"aa/bb/id/source.mp4", "aa/bb/id/sub/x.webp", "aa/bb/other/y.mp4"} {
		if _, err := store.Put(key, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	var keys []string
	for key, err := range store.List("aa/bb/id") {
		testutil.NoError(t, err)
		keys = append(keys, key)
	}
	if strings.Join(keys, ",") != "aa/bb/id/source.mp4,aa/bb/id/sub/x.webp" {
		t.Fatalf("List = %v", keys)
	}
	for _, prefix := range []string{"missing", "aa/bb/id/source.mp4"} {
		for key, err := range store.List(prefix) {
			t.Fatalf("List(%q) yielded %v, %v", prefix, key, err)
		}
	}
	var listErr error
	for _, err := range store.List("../x") {
		listErr = err
	}
	if !errors.Is(listErr, ErrKeyEscapesRoot) {
		t.Fatalf("List escape: %v", listErr)
	}
}

func TestDownloadAndUploadFromFile(t *testing.T) {
	store := newTestStore(t)
	work := t.TempDir()
	local := filepath.Join(work, "encoded.mp4")
	testutil.NoError(t, os.WriteFile(local, []byte("encoded"), 0o644))
	old := time.Now().Add(-time.Hour)
	testutil.NoError(t, os.Chtimes(local, old, old))
	size, err := store.UploadFromFile(local, "aa/bb/id/720p.mp4")
	if err != nil || size != 7 {
		t.Fatalf("UploadFromFile = %d, %v", size, err)
	}
	info, _ := store.Stat("aa/bb/id/720p.mp4")
	if info.ModTime.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("published mtime %v not refreshed", info.ModTime)
	}

	dest := filepath.Join(work, "nested", "copy.mp4")
	testutil.NoError(t, store.DownloadToFile("aa/bb/id/720p.mp4", dest))
	data, _ := os.ReadFile(dest)
	if string(data) != "encoded" {
		t.Fatalf("downloaded %q", data)
	}
	// An existing destination is replaced.
	testutil.NoError(t, store.DownloadToFile("aa/bb/id/720p.mp4", dest))

	path, err := store.LocalPath("aa/bb/id/720p.mp4")
	if err != nil || !strings.HasSuffix(path, "/aa/bb/id/720p.mp4") {
		t.Fatalf("LocalPath = %q, %v", path, err)
	}
	if _, err := store.LocalPath("aa/bb/id/missing.mp4"); err == nil {
		t.Fatal("LocalPath of a missing object succeeded")
	}
}
