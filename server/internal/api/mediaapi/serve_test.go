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

	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestHeadUsesOnlyMetadata(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "video.mp4"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := openMedia(httptest.NewRequest(http.MethodHead, "/", nil), store, "video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer closeMedia(obj)
	if obj.File != nil || obj.Size != 4 {
		t.Fatalf("HEAD opened media or lost metadata: %+v", obj)
	}
}

func TestParseRange(t *testing.T) {
	cases := []struct {
		header     string
		size       int64
		start, end int64
		kind       rangeKind
	}{
		{"bytes=0-0", 10, 0, 0, rangeSatisfiable},
		{"bytes=0-", 10, 0, 9, rangeSatisfiable},
		{"bytes=9-", 10, 9, 9, rangeSatisfiable},
		{"bytes=10-", 10, 0, 0, rangeUnsatisfiable},
		{"bytes=3-2", 10, 0, 0, rangeUnsatisfiable},
		{"bytes=2-99", 10, 2, 9, rangeSatisfiable},
		{"bytes=-1", 10, 9, 9, rangeSatisfiable},
		{"bytes=-10", 10, 0, 9, rangeSatisfiable},
		{"bytes=-11", 10, 0, 9, rangeSatisfiable},
		{"bytes=-0", 10, 0, 0, rangeUnsatisfiable},
		{"bytes=-1", 0, 0, 0, rangeUnsatisfiable},
		{"bytes=0-", 0, 0, 0, rangeUnsatisfiable},
		{"bytes=-", 10, 0, 0, rangeNone},
		{"bytes=1-2,4-5", 10, 0, 0, rangeNone},
		{"bytes=+1-2", 10, 0, 0, rangeNone},
		{"Bytes=1-2", 10, 0, 0, rangeNone},
		{"bytes=1--2", 10, 0, 0, rangeNone},
		{"bytes=99999999999999999999-", 10, 0, 0, rangeUnsatisfiable},
		{"bytes=-99999999999999999999", 10, 0, 9, rangeSatisfiable},
		{"\tbytes=1-2 ", 10, 1, 2, rangeSatisfiable},
	}
	for _, c := range cases {
		start, end, kind := parseRange(c.header, c.size)
		if kind != c.kind || (kind == rangeSatisfiable && (start != c.start || end != c.end)) {
			t.Errorf("parseRange(%q, %d) = %d, %d, %d; want %d, %d, %d", c.header, c.size, start, end, kind, c.start, c.end, c.kind)
		}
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
		{f.anon, base + "source", 1},
		{f.anon, base + "renditions/720p", 1},
		{f.anon, base + "thumbnail", 1},
		{f.anon, base + "thumbnail?w=320", 1},
		{f.anon, base + "download", 1},
		{f.asAuthor, base + "original", 1},
		{f.asAuthor, base + "waveform", 1},
		{f.anon, "/api/v1/oembed?url=" + url.QueryEscape("/games/x/clips/"+c.ID), 1},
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
	f.anon.Get("/api/v1/clips/"+c.ID+"/media/source", "Range", "bytes=0-0")
	before := openFDs(t)

	for i, p := range []string{path, "/api/v1/clips/" + c.ID + "/media/download"} {
		conn, err := net.Dial("tcp", strings.TrimPrefix(f.anon.BaseURL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		seen := strings.Count(f.logs.String(), "path="+p+" ")
		fmt.Fprintf(conn, "GET %s?n=%d HTTP/1.1\r\nHost: test\r\n\r\n", p, i)
		reader := bufio.NewReader(conn)
		res, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.CopyN(io.Discard, res.Body, 64<<10); err != nil {
			t.Fatal(err)
		}
		conn.Close()
		f.waitForAccessLog(p, seen+1)
	}

	deadline := time.Now().Add(5 * time.Second)
	for openFDs(t) > before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if after := openFDs(t); after > before {
		t.Errorf("open descriptors grew from %d to %d", before, after)
	}
	if logs := f.logs.String(); strings.Contains(logs, "level=ERROR") {
		t.Errorf("cancelled download logged an error:\n%s", logs)
	}
}

// The benchmarks drive the full handler stack over a real TCP connection, so
// the numbers include the sendfile path the server uses in production.
func BenchmarkThumbnail(b *testing.B) {
	f := newFixture(b, false)
	c := f.clip(clipRow{Thumb: true})
	f.put(f.storage.Thumbnails, c.ThumbKey, pattern(40<<10))
	f.put(f.storage.Thumbnails, c.ThumbKey+".w320.webp", pattern(12<<10))
	for _, bc := range []struct{ name, query string }{{"jpeg", ""}, {"webp320", "?w=320"}} {
		b.Run(bc.name, func(b *testing.B) {
			benchGet(b, f.anon.BaseURL+"/api/v1/clips/"+c.ID+"/media/thumbnail"+bc.query, nil, 200)
		})
	}
}

func BenchmarkRenditionRange(b *testing.B) {
	f := newFixture(b, false)
	c := f.clip(clipRow{})
	f.put(f.storage.Clips, f.rendition(c.ID, "720p", true), pattern(4<<20))
	path := f.anon.BaseURL + "/api/v1/clips/" + c.ID + "/media/renditions/720p"
	b.Run("range64k", func(b *testing.B) {
		benchGet(b, path, http.Header{"Range": {"bytes=0-65535"}}, 206)
	})
	b.Run("full4m", func(b *testing.B) {
		benchGet(b, path, nil, 200)
	})
}

func BenchmarkUserAsset(b *testing.B) {
	f := newFixture(b, false)
	key, _ := storage.VersionedAssetKey("0b8f8f4e-3a52-4f43-9d7c-6d2a5d1e4f10", storage.AssetAvatar, "0123456789abcdef0123456789abcdef")
	f.put(f.storage.Assets, key, pattern(20<<10))
	benchGet(b, f.anon.BaseURL+"/api/v1/assets/users/"+key, nil, 200)
}

func benchGet(b *testing.B, target string, header http.Header, status int) {
	transport := &http.Transport{MaxIdleConnsPerHost: 64, DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	var bytes int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req, _ := http.NewRequest(http.MethodGet, target, nil)
			for k, v := range header {
				req.Header[k] = v
			}
			res, err := client.Do(req)
			if err != nil {
				b.Error(err)
				return
			}
			n, _ := io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != status {
				b.Errorf("status %d", res.StatusCode)
				return
			}
			bytes = n
		}
	})
	b.SetBytes(bytes)
}
