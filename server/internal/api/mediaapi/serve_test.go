package mediaapi

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestHeadUsesOnlyMetadata(t *testing.T) {
	dir := t.TempDir()
	testutil.NoError(t, os.WriteFile(filepath.Join(dir, "video.mp4"), []byte("data"), 0600))
	store, err := storage.NewStore(dir)
	testutil.NoError(t, err)
	obj, err := openMedia(httptest.NewRequest(http.MethodHead, "/", nil), store, "video.mp4")
	testutil.NoError(t, err)
	defer closeMedia(obj)
	if obj.File != nil || obj.Size != 4 {
		t.Fatalf("HEAD opened media or lost metadata: %+v", obj)
	}
}

// One SQL statement per clip request for an anonymous viewer, none for an
// image asset. A signed-in viewer adds the session lookup, which the auth
// package caches per request (not counted here).
func TestStatementsPerOperation(t *testing.T) {
	f := newFixture(t, false)
	c := f.clip(clipRow{Thumb: true, Waveform: true})
	f.put(f.storage.Clips, c.SourceKey, []byte("source"))
	f.put(f.storage.Clips, c.WaveformKey, []byte("wave"))
	f.put(f.storage.Thumbnails, c.ThumbKey, []byte("jpeg"))
	f.put(f.storage.Clips, f.rendition(c.ID, "720p", true), []byte("rendition"))
	base := "/api/v1/clips/" + c.ID + "/media/"
	cases := []struct {
		client *testutil.Client
		path   string
		want   int64
	}{
		{f.Client, base + "source", 1},
		{f.Client, base + "renditions/720p", 1},
		{f.Client, base + "thumbnail", 1},
		{f.Client, base + "thumbnail?w=320", 1},
		{f.Client, base + "download", 1},
		{f.asAuthor, base + "original", 1},
		{f.asAuthor, base + "waveform", 1},
		{f.Client, "/api/v1/oembed?url=" + url.QueryEscape("/games/x/clips/"+c.ID), 1},
	}
	for _, tc := range cases {
		var status int
		n := f.statements(func() { status = tc.client.Get(tc.path).StatusCode })
		if status != 200 || n != tc.want {
			t.Errorf("%s: status %d, %d statements, want %d", tc.path, status, n, tc.want)
		}
	}
}

// A client that drops a download half way must not leak the descriptor or
// log an error.
func TestCancelledDownloadReleasesFile(t *testing.T) {
	f := newFixture(t, false)
	c := f.clip(clipRow{})
	f.put(f.storage.Clips, c.SourceKey, pattern(32<<20))
	path := "/api/v1/clips/" + c.ID + "/media/source"

	// Warm up the server's own descriptors (listener, connection pool).
	f.Client.Get("/api/v1/clips/"+c.ID+"/media/source", "Range", "bytes=0-0")
	before := httpxtest.OpenFiles(t)

	for i, p := range []string{path, "/api/v1/clips/" + c.ID + "/media/download"} {
		conn, err := net.Dial("tcp", strings.TrimPrefix(f.Client.BaseURL, "http://"))
		testutil.NoError(t, err)
		seen := strings.Count(f.logs.String(), "path="+p+" ")
		fmt.Fprintf(conn, "GET %s?n=%d HTTP/1.1\r\nHost: test\r\n\r\n", p, i)
		reader := bufio.NewReader(conn)
		res, err := http.ReadResponse(reader, nil)
		testutil.NoError(t, err)
		if _, err := io.CopyN(io.Discard, res.Body, 64<<10); err != nil {
			t.Fatal(err)
		}
		conn.Close()
		f.waitForAccessLog(p, seen+1)
	}

	testutil.Eventually(t, 5*time.Second, "cancelled download descriptors to close", func() (bool, string) {
		after := httpxtest.OpenFiles(t)
		return after <= before, fmt.Sprintf("open descriptors grew from %d to %d", before, after)
	})
	if logs := f.logs.String(); strings.Contains(logs, "level=ERROR") {
		t.Errorf("cancelled download logged an error:\n%s", logs)
	}
}
