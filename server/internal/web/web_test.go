package web

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

const testIndex = `<!doctype html>
<html>
  <head>
    <script nonce="__FUNKBILD_CSP_NONCE__">theme()</script>
    <!-- funkbild:head -->
    <title>Funkbild</title>
    <meta property="og:title" content="Funkbild" />
    <!-- /funkbild:head -->
  </head>
  <body nonce-check="__FUNKBILD_CSP_NONCE__">
    <!-- funkbild:bootstrap -->
    <script type="module" src="/assets/app-abc123.js"></script>
  </body>
</html>
`

const secret = "TOP SECRET OUTSIDE DIST"

// An empty type marks a file that cannot be fetched directly.
var distFiles = map[string]struct{ body, contentType string }{
	"/index.html":              {testIndex, ""},
	"/logo.png":                {"PNG-LOGO", "image/png"},
	"/logo.svg":                {"<svg>logo</svg>", "image/svg+xml"},
	"/logo.svg.br":             {"BR-SVG", ""},
	"/robots.txt":              {"User-agent: *", "text/plain; charset=utf-8"},
	"/unlisted.svg":            {"<svg>unlisted</svg>", ""},
	"/assets/app-abc123.js":    {strings.Repeat("console.log(1);", 100), "text/javascript; charset=utf-8"},
	"/assets/app-abc123.js.br": {"BR-JS", ""},
	"/assets/app-abc123.js.gz": {"GZ-JS!", ""},
	"/assets/style-1.css":      {"body{}", "text/css; charset=utf-8"},
	"/assets/style-1.css.gz":   {"GZ-CSS", ""},
	"/assets/data.json":        {`{"a":1}`, "application/json; charset=utf-8"},
	"/assets/page.html":        {"<p>x</p>", "text/html; charset=utf-8"},
	"/assets/mod.mjs":          {"export{}", "text/javascript; charset=utf-8"},
	"/assets/img.png":          {"PNG", "image/png"},
	"/assets/img.jpg":          {"JPG", "image/jpeg"},
	"/assets/img.jpeg":         {"JPEG", "image/jpeg"},
	"/assets/icon.svg":         {"<svg/>", "image/svg+xml"},
	"/assets/img.webp":         {"WEBP", "image/webp"},
	"/assets/fav.ico":          {"ICO", "image/x-icon"},
	"/assets/notes.txt":        {"notes", "text/plain; charset=utf-8"},
	"/assets/font.woff2":       {"WOFF2", "font/woff2"},
	"/assets/font.woff":        {"WOFF", "font/woff"},
	"/assets/site.webmanifest": {"{}", "application/octet-stream"},
	"/assets/blob.bin":         {"BIN", "application/octet-stream"},
	"/assets/archive.tar.gz":   {"TARGZ", "application/octet-stream"},
	"/assets/nested/deep-1.js": {"deep", "text/javascript; charset=utf-8"},
}

// writeDist builds a web build in a temporary directory, with a file beside
// it that traversal attempts aim for.
func writeDist(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	for route, file := range distFiles {
		path := filepath.Join(dist, filepath.FromSlash(strings.TrimPrefix(route, "/")))
		testutil.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		testutil.NoError(t, os.WriteFile(path, []byte(file.body), 0o644))
	}
	testutil.NoError(t, os.WriteFile(filepath.Join(root, "secret.txt"), []byte(secret), 0o644))
	testutil.NoError(t, os.Mkdir(filepath.Join(dist, "assets", "dir.js"), 0o755))
	return dist
}

type fakeClips map[string]*linkpreview.Clip

func (f fakeClips) PreviewClip(_ context.Context, id string) (*linkpreview.Clip, error) {
	if id == "not-a-uuid" {
		return nil, errors.New(`invalid input syntax for type uuid: "not-a-uuid"`)
	}
	return f[id], nil
}

type fakeSessions struct{ data *auth.SessionData }

func (f *fakeSessions) Get(*http.Request) (*auth.SessionData, error) { return f.data, nil }

const visibleID = "11111111-1111-1111-1111-111111111111"

var visibleClip = &linkpreview.Clip{
	ID: visibleID, Title: `</title><script>alert("x")</script> $& $1`, AuthorUsername: "zek",
	Game:      &linkpreview.Game{Slug: "cs2", Name: "Counter-Strike 2"},
	MediaKind: "video", Width: 1920, Height: 1080, ThumbVersion: "thumb",
	PlaybackVersion: "src", PlaybackContentType: "video/mp4", PlaybackCodecs: "avc1.64002a",
}

type fixture struct {
	dist     string
	web      *Web
	config   identity.PublicAuthConfig
	sessions *fakeSessions
	server   *httptest.Server
	client   *http.Client
}

const providerName = "</script><script>x()</script> a\u2028b\u2029c $&"

func newFixture(t testing.TB) *fixture {
	t.Helper()
	f := &fixture{
		dist:     writeDist(t),
		config:   identity.PublicAuthConfig{OIDC: &identity.PublicOIDCConfig{DisplayName: providerName}},
		sessions: &fakeSessions{},
	}
	w, err := New(Options{
		Dir: f.dist, Production: true, PublicServerURL: "https://funkbild.example/ignored/path",
		Clips: fakeClips{visibleID: visibleClip}, Sessions: f.sessions,
		PublicAuthConfig: func() identity.PublicAuthConfig { return f.config },
	})
	testutil.NoError(t, err)
	f.web = w

	router := httpx.NewRouter("/api/v1")
	router.Mount("GET /health", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"status": "ok"})
	})
	router.Handle("getThing", "GET", "/things/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{})
	})
	w.Register(router)
	var handler http.Handler = router
	handler = httpx.SecureHeaders(handler)
	// Stands in for CORS, which adds Vary: Origin before the handler runs.
	handler = varyOrigin(handler)
	f.server = httptest.NewServer(handler)
	t.Cleanup(f.server.Close)
	f.client = &http.Client{
		// Keep Accept-Encoding under the test's control and bodies raw.
		Transport:     &http.Transport{DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return f
}

func varyOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		next.ServeHTTP(w, r)
	})
}

type response struct {
	status int
	header http.Header
	body   string
}

func (f *fixture) do(t testing.TB, method, path string, header ...string) response {
	t.Helper()
	req, err := http.NewRequest(method, f.server.URL+path, nil)
	testutil.NoError(t, err)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := f.client.Do(req)
	testutil.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	testutil.NoError(t, err)
	return response{res.StatusCode, res.Header, string(body)}
}

// raw sends a request line verbatim, so the client cannot clean the path.
func (f *fixture) raw(t *testing.T, target string) response {
	t.Helper()
	conn, err := net.Dial("tcp", f.server.Listener.Addr().String())
	testutil.NoError(t, err)
	defer conn.Close()
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", target)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	testutil.NoError(t, err)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return response{res.StatusCode, res.Header, string(body)}
}

func assertNotFound(t *testing.T, label string, r response) {
	t.Helper()
	if r.status != 404 || r.body != "404 Not Found" || r.header.Get("Content-Type") != "text/plain; charset=UTF-8" {
		t.Errorf("%s: got %d %q %q, want the plain-text 404", label, r.status, r.header.Get("Content-Type"), r.body)
	}
}

func TestEncodingNegotiation(t *testing.T) {
	f := newFixture(t)
	const script = "/assets/app-abc123.js"
	identity := distFiles[script].body
	cases := []struct {
		path, accept, encoding, body string
	}{
		{script, "", "", identity},
		{script, "gzip, deflate, br", "br", "BR-JS"},
		{script, "gzip", "gzip", "GZ-JS!"},
		{script, "BR", "br", "BR-JS"},
		{script, "br;q=0, gzip", "gzip", "GZ-JS!"},
		{script, "br;q=0.0, gzip;q=0", "", identity},
		{script, "br;q=0.001", "br", "BR-JS"},
		{script, "gzip;q=1, br;q=0.1", "gzip", "GZ-JS!"},
		{script, "br; Q=0, gzip", "gzip", "GZ-JS!"},
		{script, "br;q=", "", identity},
		{script, "*", "br", "BR-JS"},
		{script, "*, br;q=0", "gzip", "GZ-JS!"},
		{script, "identity, gzip;q=0.5", "", identity},
		{script, "identity", "", identity},
		{script, "br ;q=1", "br", "BR-JS"},
		{script, "br;level=1;q=0", "", identity},
		{script, "br;q=abc", "", identity},
		{script, "x-gzip", "", identity},
		{script, "gzip;q=0, gzip", "gzip", "GZ-JS!"},
		{script, "gzip ;q=1", "gzip", "GZ-JS!"},
		{"/assets/style-1.css", " Gzip;q=0.5 ,BR;q=1", "gzip", "GZ-CSS"},
		{"/assets/style-1.css", "br, gzip", "gzip", "GZ-CSS"},
		{"/assets/style-1.css", "br", "", "body{}"},
		{"/logo.svg", "br", "br", "BR-SVG"},
	}
	for _, tc := range cases {
		r := f.do(t, "GET", tc.path, "Accept-Encoding", tc.accept)
		label := tc.path + " [" + tc.accept + "]"
		if r.status != 200 || r.header.Get("Content-Encoding") != tc.encoding || r.body != tc.body {
			t.Errorf("%s: got %d encoding %q body %q, want %q %q", label, r.status, r.header.Get("Content-Encoding"), r.body, tc.encoding, tc.body)
		}
		if got := r.header.Get("Content-Length"); got != fmt.Sprint(len(tc.body)) {
			t.Errorf("%s: Content-Length %s, want %d", label, got, len(tc.body))
		}
		if got := r.header.Values("Vary"); strings.Join(got, ",") != "Origin,Accept-Encoding" {
			t.Errorf("%s: Vary %q", label, got)
		}
		// The content type is the requested file's, not the variant's.
		if ct := r.header.Get("Content-Type"); ct != distFiles[tc.path].contentType {
			t.Errorf("%s: Content-Type %q", label, ct)
		}
	}

	// Precompressible without variants still varies; other types do not.
	if got := f.do(t, "GET", "/assets/notes.txt", "Accept-Encoding", "br").header.Values("Vary"); strings.Join(got, ",") != "Origin,Accept-Encoding" {
		t.Errorf("notes.txt Vary %q", got)
	}
	if got := f.do(t, "GET", "/assets/img.png", "Accept-Encoding", "br").header.Values("Vary"); strings.Join(got, ",") != "Origin" {
		t.Errorf("img.png Vary %q", got)
	}

	// In the build root only the fixed files are served; anything else is
	// a page path.
	if r := f.do(t, "GET", "/logo.svg.br"); r.status != 200 || !strings.Contains(r.body, "theme()") {
		t.Errorf("/logo.svg.br: got %d, want the shell", r.status)
	}
}

func TestAssetMisses(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{
		"/assets/missing-1.js",
		"/assets/app-abc123.js.br",
		"/assets/style-1.css.gz",
		"/assets/",
		"/assets",
		"/assets/dir.js",
		"/assets/nested",
		"/assets/nested/",
		"/assets/APP-ABC123.JS",
		"/assets/app-abc123.js/",
	} {
		assertNotFound(t, path, f.do(t, "GET", path))
	}
}

func TestTraversal(t *testing.T) {
	f := newFixture(t)
	for _, target := range []string{
		"/assets/../secret.txt",
		"/assets/../../secret.txt",
		"/assets/%2e%2e/secret.txt",
		"/assets/%2e%2e/%2e%2e/secret.txt",
		"/assets/..%2fsecret.txt",
		"/assets/..%2f..%2fsecret.txt",
		"/assets/%2e%2e%2f%2e%2e%2fsecret.txt",
		"/assets/..%5c..%5csecret.txt",
		"/assets/....//secret.txt",
		"/assets//../secret.txt",
		"/assets/%252e%252e/secret.txt",
		"/assets/%00/../index.html",
		"/assets/..",
		"/robots.txt/../../secret.txt",
		"/../secret.txt",
	} {
		r := f.raw(t, target)
		if strings.Contains(r.body, secret) {
			t.Errorf("%s: served the file outside dist", target)
		}
		// Either the router redirects the unclean path, or the lookup misses.
		switch r.status {
		case http.StatusNotFound, http.StatusBadRequest:
		case http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			if loc := r.header.Get("Location"); strings.Contains(loc+"/", "/../") {
				t.Errorf("%s: redirect to unclean %q", target, loc)
			}
		default:
			t.Errorf("%s: got %d %q", target, r.status, r.body)
		}
	}

	// Below the router (which redirects unclean paths), the handler itself
	// only answers indexed names.
	for _, path := range []string{"/assets/../secret.txt", "/assets/../../secret.txt", "/assets/./app-abc123.js", "/assets/nested/../app-abc123.js", "/assets/../index.html"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.URL.Path = path
		rec := httptest.NewRecorder()
		testutil.NoError(t, f.web.Serve(rec, req))
		if rec.Code != 404 || rec.Body.String() != "404 Not Found" {
			t.Errorf("Serve(%s) = %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestStaticFiles(t *testing.T) {
	f := newFixture(t)
	check := func(path, source string) {
		t.Helper()
		r := f.do(t, "GET", path)
		want := distFiles[source]
		if r.status != 200 || r.header.Get("Content-Type") != want.contentType || r.body != want.body {
			t.Errorf("%s: got %d %q %q, want 200 %q %q", path, r.status, r.header.Get("Content-Type"), r.body, want.contentType, want.body)
		}
		cache := "public, max-age=86400"
		if strings.HasPrefix(path, "/assets/") {
			cache = "public, max-age=31536000, immutable"
		}
		if got := r.header.Get("Cache-Control"); got != cache {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, cache)
		}
		if got := r.header.Get("Content-Length"); got != fmt.Sprint(len(want.body)) {
			t.Errorf("%s: Content-Length %q, want %d", path, got, len(want.body))
		}
		absent := []string{"Last-Modified", "Accept-Ranges", "Content-Encoding"}
		if strings.HasPrefix(path, "/assets/") {
			// Hashed names never need a validator.
			absent = append(absent, "ETag")
		} else if got, want := r.header.Get("ETag"), contentETag(want.body); got != want {
			t.Errorf("%s: ETag %q, want %q", path, got, want)
		}
		for _, absent := range absent {
			if v := r.header.Get(absent); v != "" {
				t.Errorf("%s: unexpected %s: %q", path, absent, v)
			}
		}
	}
	for path, file := range distFiles {
		if file.contentType != "" {
			check(path, path)
		}
	}
	check("/favicon.ico", "/logo.png")

	// Range and conditional headers are ignored on hashed assets.
	r := f.do(t, "GET", "/assets/img.png", "Range", "bytes=0-1", "If-Modified-Since", "Mon, 01 Jan 2124 00:00:00 GMT", "If-None-Match", "*")
	if r.status != 200 || r.body != "PNG" {
		t.Errorf("conditional/range: got %d %q", r.status, r.body)
	}

	if got := f.do(t, "GET", "/robots.txt").header.Values("Vary"); strings.Join(got, ",") != "Origin,Accept-Encoding" {
		t.Errorf("robots.txt Vary %q", got)
	}
	assertNotFound(t, "missing apple-touch-icon", f.do(t, "GET", "/apple-touch-icon.png"))
	for _, path := range []string{"/index.html", "/unlisted.svg", "/logo.png/", "/robots.txt/x"} {
		if r := f.do(t, "GET", path); r.status != 200 || !strings.Contains(r.body, "theme()") {
			t.Errorf("%s: want the app shell, got %d %q", path, r.status, r.body)
		}
	}
}

var nonceAttr = regexp.MustCompile(`nonce(?:-check)?="([^"]*)"`)

func TestShell(t *testing.T) {
	f := newFixture(t)
	seen := map[string]bool{}
	for range 3 {
		r := f.do(t, "GET", "/some/page?x=1")
		if r.status != 200 {
			t.Fatalf("status %d", r.status)
		}
		for name, want := range map[string]string{
			"Content-Type":           "text/html; charset=utf-8",
			"Cache-Control":          "no-cache",
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "same-origin",
		} {
			if got := r.header.Get(name); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
		if got := r.header.Get("Content-Length"); got != fmt.Sprint(len(r.body)) {
			t.Errorf("Content-Length %q for %d bytes", got, len(r.body))
		}
		csp := r.header.Get("Content-Security-Policy")
		m := regexp.MustCompile(`script-src 'self' 'nonce-([A-Za-z0-9+/=]{24})';`).FindStringSubmatch(csp)
		if m == nil {
			t.Fatalf("CSP without nonce: %q", csp)
		}
		nonce := m[1]
		if csp != httpx.CSPWithNonce(nonce) {
			t.Errorf("CSP %q", csp)
		}
		if seen[nonce] {
			t.Errorf("nonce %s repeated", nonce)
		}
		seen[nonce] = true

		attrs := nonceAttr.FindAllStringSubmatch(r.body, -1)
		if len(attrs) != 3 {
			t.Fatalf("want 3 nonce attributes, got %d in %s", len(attrs), r.body)
		}
		for _, a := range attrs {
			if a[1] != nonce {
				t.Errorf("document nonce %q, header nonce %q", a[1], nonce)
			}
		}
		if strings.Contains(r.body, "__FUNKBILD_CSP_NONCE__") || strings.Contains(r.body, "funkbild:bootstrap") {
			t.Error("marker left in document")
		}
		// The default head stays, markers included.
		if !strings.Contains(r.body, "<!-- funkbild:head -->\n    <title>Funkbild</title>") {
			t.Error("default head missing")
		}
		_, boot, ok := strings.Cut(r.body, `<script nonce="`+nonce+`">globalThis.__FUNKBILD_PUBLIC_CONFIG__=`)
		raw, _, closed := strings.Cut(boot, "</script>\n    <script type=\"module\"")
		if !ok || !closed || strings.ContainsAny(raw, "<\u2028\u2029") || !strings.Contains(raw, `> a\u2028b\u2029c $&`) {
			t.Fatalf("missing or improperly escaped public config: %q", raw)
		}
		var cfg identity.PublicAuthConfig
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg.OIDC == nil || cfg.OIDC.DisplayName != providerName {
			t.Errorf("public config did not round-trip: %s (%v)", raw, err)
		}
	}

	// /api without a slash and /health/ get the shell; /health and /api/...
	// do not.
	for _, path := range []string{"/api", "/health/", "/games/cs2/clips"} {
		if r := f.do(t, "GET", path); r.status != 200 || !strings.Contains(r.body, "theme()") {
			t.Errorf("%s: got %d", path, r.status)
		}
	}
	if r := f.do(t, "GET", "/health"); r.status != 200 || !strings.Contains(r.body, `"ok"`) {
		t.Errorf("/health: got %d %q", r.status, r.body)
	}
	for _, path := range []string{"/api/nope", "/api/v1/nope", "/api/v1/"} {
		r := f.do(t, "GET", path)
		if r.status != 404 || !strings.Contains(r.body, `"not_found"`) {
			t.Errorf("%s: got %d %q, want the JSON 404", path, r.status, r.body)
		}
	}
	// API 405s survive the catch-all.
	if r := f.do(t, "POST", "/api/v1/things/1"); r.status != 405 {
		t.Errorf("POST known API path: got %d %q", r.status, r.body)
	}

	// /health and /.well-known/funkbild without mounted routes get the plain 404.
	for _, path := range []string{"/health", "/.well-known/funkbild"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		if err := f.web.Serve(rec, req); err != nil || rec.Code != 404 || rec.Body.String() != "404 Not Found" {
			t.Errorf("%s without route: %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestClipHead(t *testing.T) {
	f := newFixture(t)
	wantHead := string(linkpreview.AppendHead(nil, visibleClip, "https://funkbild.example"))
	for _, path := range []string{
		"/games/cs2/clips/" + visibleID,
		"/games/other-slug/clips/" + visibleID + "/",
		"/games/uncategorised/clips/" + visibleID + "?utm=x",
	} {
		r := f.do(t, "GET", path)
		if r.status != 200 {
			t.Fatalf("%s: status %d", path, r.status)
		}
		if !strings.Contains(r.body, "    "+wantHead+"\n  </head>") {
			t.Errorf("%s: clip head missing:\n%s", path, r.body)
		}
		if strings.Contains(r.body, "<title>Funkbild</title>") || strings.Contains(r.body, "funkbild:head") {
			t.Errorf("%s: default head region left", path)
		}
		// The hostile title is escaped everywhere, and $& stays literal.
		if strings.Contains(r.body, `<script>alert`) || !strings.Contains(r.body, `<title>&lt;/title&gt;&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt; $&amp; $1 | Funkbild</title>`) {
			t.Errorf("%s: title not escaped:\n%s", path, r.body)
		}
		if !strings.Contains(r.body, `<meta property="og:url" content="https://funkbild.example/games/cs2/clips/`+visibleID+`" />`) {
			t.Errorf("%s: canonical og:url missing", path)
		}
		// The nonce is still injected and the clip text is not rewritten.
		if len(nonceAttr.FindAllString(r.body, -1)) != 3 {
			t.Errorf("%s: nonces missing", path)
		}
	}

	for _, path := range []string{
		"/games/cs2/clips/22222222-2222-2222-2222-222222222222", // not visible
		"/games/cs2/clips/not-a-uuid",                           // lookup error
		"/library/clips/" + visibleID,                           // not a permalink
		"/games/cs2/clips/" + visibleID + "/edit",
	} {
		r := f.do(t, "GET", path)
		if r.status != 200 || !strings.Contains(r.body, "<!-- funkbild:head -->\n    <title>Funkbild</title>") || strings.Contains(r.body, "og:site_name") {
			t.Errorf("%s: want default head, got %d\n%s", path, r.status, r.body)
		}
	}
}

func TestSignInGate(t *testing.T) {
	f := newFixture(t)
	f.config.RequireAuthToBrowse = true
	cases := []struct {
		path   string
		status int
	}{
		{"/", 302},
		{"/feed", 302},
		{"/login", 200},
		{"/setup", 200},
		{"/sign-up", 200},
		{"/enroll", 200},
		{"/recover", 200},
		{"/login/", 302},
		{"/device/authorize", 200},
		{"/device/authorize/", 302},
		{"/recovery-key", 302},
		{"/games/cs2/clips/" + visibleID, 200},
		{"/games/cs2/clips/22222222-2222-2222-2222-222222222222", 302},
		{"/games/cs2/clips/not-a-uuid", 302},
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, tc := range cases {
			r := f.do(t, method, tc.path)
			if r.status != tc.status {
				t.Errorf("%s %s: got %d, want %d", method, tc.path, r.status, tc.status)
			}
			if tc.status == 302 && (r.header.Get("Location") != "/login" || r.body != "") {
				t.Errorf("%s %s: Location %q body %q", method, tc.path, r.header.Get("Location"), r.body)
			}
		}
	}
	// Assets and static files are not gated.
	if r := f.do(t, "GET", "/assets/img.png"); r.status != 200 {
		t.Errorf("gated asset: %d", r.status)
	}
	f.sessions.data = &auth.SessionData{User: auth.User{ID: "u", Status: "active"}}
	if r := f.do(t, "GET", "/feed"); r.status != 200 {
		t.Errorf("signed in: got %d", r.status)
	}
}

func TestHead(t *testing.T) {
	f := newFixture(t)
	get := f.do(t, "GET", "/assets/app-abc123.js", "Accept-Encoding", "br")
	head := f.do(t, "HEAD", "/assets/app-abc123.js", "Accept-Encoding", "br")
	if head.status != 200 || head.body != "" {
		t.Errorf("HEAD asset: %d %q", head.status, head.body)
	}
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Cache-Control", "Vary"} {
		if strings.Join(get.header.Values(name), ",") != strings.Join(head.header.Values(name), ",") {
			t.Errorf("HEAD %s = %q, GET %q", name, head.header.Values(name), get.header.Values(name))
		}
	}

	// HEAD does not open the file: it still answers after the file is gone,
	// while GET finds it missing.
	testutil.NoError(t, os.Remove(filepath.Join(f.dist, "assets", "img.png")))
	if r := f.do(t, "HEAD", "/assets/img.png"); r.status != 200 || r.header.Get("Content-Length") != "3" {
		t.Errorf("HEAD removed file: %d %q", r.status, r.header.Get("Content-Length"))
	}
	assertNotFound(t, "GET removed file", f.do(t, "GET", "/assets/img.png"))
	if r := f.do(t, "HEAD", "/assets/missing.js"); r.status != 404 || r.body != "" {
		t.Errorf("HEAD missing: %d %q", r.status, r.body)
	}

	// The shell's HEAD has the headers and no body or Content-Length.
	r := f.do(t, "HEAD", "/")
	if r.status != 200 || r.body != "" || r.header.Get("Content-Type") != "text/html; charset=utf-8" ||
		r.header.Get("Cache-Control") != "no-cache" || r.header.Get("Content-Length") != "" ||
		!strings.Contains(r.header.Get("Content-Security-Policy"), "'nonce-") {
		t.Errorf("HEAD shell: %d %q %v", r.status, r.body, r.header)
	}
}

func TestMethods(t *testing.T) {
	f := newFixture(t)
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "QUERY"} {
		for _, path := range []string{"/", "/assets/app-abc123.js", "/logo.png", "/games/cs2/clips/" + visibleID, "/health"} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			testutil.NoError(t, f.web.Serve(rec, req))
			if rec.Code != 404 || rec.Body.String() != "404 Not Found" || rec.Header().Get("Content-Type") != "text/plain; charset=UTF-8" {
				t.Errorf("%s %s: %d %q", method, path, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestNew(t *testing.T) {
	deps := Options{
		Clips: fakeClips{}, Sessions: &fakeSessions{},
		PublicAuthConfig: func() identity.PublicAuthConfig { return identity.PublicAuthConfig{} },
	}

	w, err := New(deps)
	if w != nil || err != nil {
		t.Errorf("empty dir: %v %v", w, err)
	}
	w.Register(httpx.NewRouter("/api/v1")) // nil-safe

	deps.Dir = filepath.Join(t.TempDir(), "missing")
	if w, err := New(deps); w != nil || err != nil {
		t.Errorf("development without index.html: %v %v", w, err)
	}
	deps.Production = true
	if _, err := New(deps); err == nil || err.Error() != "Web build not found at "+deps.Dir+"; run the web build or set WEB_DIST_DIR." {
		t.Errorf("production without index.html: %v", err)
	}

	// A build without an assets directory still serves the shell.
	dir := t.TempDir()
	testutil.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644))
	deps.Dir = dir
	if w, err := New(deps); w == nil || err != nil {
		t.Errorf("minimal build: %v %v", w, err)
	}
}

func TestCompileShell(t *testing.T) {
	cfg := identity.PublicAuthConfig{OIDC: &identity.PublicOIDCConfig{DisplayName: "<"}}
	data, err := json.Marshal(cfg)
	testutil.NoError(t, err)
	bootstrap := `<script nonce="N">globalThis.__FUNKBILD_PUBLIC_CONFIG__=` + string(data) + `</script>`
	render := func(html, head string) string {
		tpl := compileShell(html)
		var buf bytes.Buffer
		testutil.NoError(t, tpl.render(&buf, "N", []byte(head), cfg))
		return buf.String()
	}
	cases := []struct{ name, html, head, want string }{
		{"no markers", "<p>x</p>", "H", "<p>x</p>"},
		{"head without close keeps defaults", "<!-- funkbild:head -->d", "H", "<!-- funkbild:head -->d"},
		{"first region, shortest", "a<!-- funkbild:head -->1<!-- /funkbild:head -->b<!-- funkbild:head -->2<!-- /funkbild:head -->", "H",
			"aHb<!-- funkbild:head -->2<!-- /funkbild:head -->"},
		{"empty head keeps region", "<!-- funkbild:head -->1<!-- /funkbild:head -->", "", "<!-- funkbild:head -->1<!-- /funkbild:head -->"},
		{"first bootstrap only", "<!-- funkbild:bootstrap --><!-- funkbild:bootstrap -->", "",
			bootstrap + "<!-- funkbild:bootstrap -->"},
		{"bootstrap inside replaced head moves to the next one",
			"<!-- funkbild:head --><!-- funkbild:bootstrap --><!-- /funkbild:head -->|<!-- funkbild:bootstrap -->", "H",
			"H|" + bootstrap},
		{"nonce everywhere, not in head", "__FUNKBILD_CSP_NONCE__<!-- funkbild:head -->__FUNKBILD_CSP_NONCE__<!-- /funkbild:head -->__FUNKBILD_CSP_NONCE____FUNKBILD_CSP_NONCE__", "__FUNKBILD_CSP_NONCE__",
			"N__FUNKBILD_CSP_NONCE__NN"},
	}
	for _, tc := range cases {
		if got := render(tc.html, tc.head); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDeviceContentPolicies(t *testing.T) {
	f := newFixture(t)
	f.sessions.data = &auth.SessionData{User: auth.User{Status: "active"}, Session: auth.Session{ClientKind: "device"}}
	r := f.do(t, "GET", "/library")
	nonce := nonceAttr.FindStringSubmatch(r.body)
	if len(nonce) != 2 || r.header.Get("Content-Security-Policy") != httpx.CSPWithNonce(nonce[1]) {
		t.Errorf("device session should use the default page policy: %s", r.header.Get("Content-Security-Policy"))
	}

	r = f.do(t, "GET", "/device/authorize")
	csp := r.header.Get("Content-Security-Policy")
	// A CSP has no way to name an IPv6 address, so the policy must not pretend
	// to: browsers drop the whole source and log an error.
	if !strings.HasSuffix(csp, "form-action 'self' http://127.0.0.1:*/callback") ||
		!strings.Contains(csp, "frame-ancestors 'none'") ||
		!strings.Contains(csp, "connect-src 'self';") ||
		!strings.Contains(csp, "script-src 'self' 'nonce-") {
		t.Errorf("unexpected consent policy: %s", csp)
	}
	if r.header.Get("Cache-Control") != "private, no-store" || r.header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("unexpected consent headers: %v", r.header)
	}
}

// contentETag is the strong ETag the server derives from a file's bytes.
func contentETag(body string) string {
	sum := sha256.Sum256([]byte(body))
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func TestStaticFileRevalidation(t *testing.T) {
	f := newFixture(t)
	png := contentETag(distFiles["/logo.png"].body)
	svg := contentETag(distFiles["/logo.svg"].body)
	svgBR := contentETag(distFiles["/logo.svg.br"].body)
	if svg == svgBR {
		t.Fatal("variants share an ETag")
	}

	check304 := func(label string, r response, etag, vary string) {
		t.Helper()
		if r.status != http.StatusNotModified || r.body != "" {
			t.Errorf("%s: got %d %q, want an empty 304", label, r.status, r.body)
		}
		if got := r.header.Get("ETag"); got != etag {
			t.Errorf("%s: ETag %q, want %q", label, got, etag)
		}
		if got := r.header.Get("Cache-Control"); got != "public, max-age=86400" {
			t.Errorf("%s: Cache-Control %q", label, got)
		}
		if got := strings.Join(r.header.Values("Vary"), ","); got != vary {
			t.Errorf("%s: Vary %q, want %q", label, got, vary)
		}
		for _, absent := range []string{"Content-Length", "Content-Type", "Content-Encoding", "Last-Modified"} {
			if v := r.header.Get(absent); v != "" {
				t.Errorf("%s: unexpected %s %q", label, absent, v)
			}
		}
	}
	for _, inm := range []string{png, "W/" + png, "*", `"other", ` + png, ` W/"x" ,` + png + ` `} {
		check304("logo.png "+inm, f.do(t, "GET", "/logo.png", "If-None-Match", inm), png, "Origin")
	}
	check304("favicon", f.do(t, "GET", "/favicon.ico", "If-None-Match", png), png, "Origin")
	check304("HEAD logo.png", f.do(t, "HEAD", "/logo.png", "If-None-Match", png), png, "Origin")

	// Each precompressed variant is its own entity.
	check304("svg identity", f.do(t, "GET", "/logo.svg", "If-None-Match", svg), svg, "Origin,Accept-Encoding")
	check304("svg br", f.do(t, "GET", "/logo.svg", "Accept-Encoding", "br", "If-None-Match", svgBR), svgBR, "Origin,Accept-Encoding")
	check304("HEAD svg br", f.do(t, "HEAD", "/logo.svg", "Accept-Encoding", "br", "If-None-Match", svgBR), svgBR, "Origin,Accept-Encoding")
	r := f.do(t, "GET", "/logo.svg", "Accept-Encoding", "br", "If-None-Match", svg)
	if r.status != 200 || r.body != distFiles["/logo.svg.br"].body || r.header.Get("ETag") != svgBR || r.header.Get("Content-Encoding") != "br" {
		t.Errorf("svg br with identity validator: %d %q %q", r.status, r.body, r.header.Get("ETag"))
	}
	head := f.do(t, "HEAD", "/logo.svg", "Accept-Encoding", "br")
	if head.status != 200 || head.header.Get("ETag") != svgBR || head.header.Get("Content-Length") != fmt.Sprint(len(distFiles["/logo.svg.br"].body)) {
		t.Errorf("HEAD svg br: %d %q %q", head.status, head.header.Get("ETag"), head.header.Get("Content-Length"))
	}

	// A stale validator gets the body.
	r = f.do(t, "GET", "/logo.png", "If-None-Match", `"stale"`)
	if r.status != 200 || r.body != distFiles["/logo.png"].body {
		t.Errorf("stale validator: %d %q", r.status, r.body)
	}

	// Revalidation answers from the startup index without opening the file;
	// a full GET of a file removed since then is the plain 404.
	testutil.NoError(t, os.Remove(filepath.Join(f.dist, "logo.png")))
	check304("removed logo.png", f.do(t, "GET", "/logo.png", "If-None-Match", png), png, "Origin")
	assertNotFound(t, "removed logo.png", f.do(t, "GET", "/logo.png"))
	if r := f.do(t, "GET", "/logo.png"); r.header.Get("ETag") != "" || r.header.Get("Cache-Control") == "public, max-age=86400" {
		t.Errorf("404 carried the file's validators: %q %q", r.header.Get("ETag"), r.header.Get("Cache-Control"))
	}
}

// discardWriter is a ResponseWriter whose ReadFrom stands in for
// net/http's sendfile path and records what it was handed.
type discardWriter struct {
	header http.Header
	src    io.Reader
}

func (w *discardWriter) Header() http.Header         { return w.header }
func (w *discardWriter) WriteHeader(int)             {}
func (w *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *discardWriter) ReadFrom(src io.Reader) (int64, error) {
	w.src = src
	return io.Copy(io.Discard, src)
}

func TestAssetCopyHandsOverTheFile(t *testing.T) {
	f := newFixture(t)
	w := &discardWriter{header: http.Header{}}
	testutil.NoError(t, f.web.Serve(w, httptest.NewRequest("GET", "/assets/app-abc123.js", nil)))
	// net's sendfile accepts a file, or what io.Copy and httpx.Copy wrap it
	// in: an *io.LimitedReader around one, or os.File's own wrapper, which
	// still exposes the descriptor. A plain reader would mean a userspace
	// copy.
	src := w.src
	if limited, ok := src.(*io.LimitedReader); ok {
		src = limited.R
	}
	if _, ok := src.(interface {
		io.Seeker
		syscall.Conn
	}); !ok {
		t.Errorf("ReadFrom got %T, want a file so net/http can sendfile", w.src)
	}
}
