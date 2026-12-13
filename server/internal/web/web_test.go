package web

import (
	"bufio"
	"bytes"
	"context"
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
	"testing"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/web/linkpreview"
)

const testIndex = `<!doctype html>
<html>
  <head>
    <script nonce="__ALLOY_CSP_NONCE__">theme()</script>
    <!-- alloy:head -->
    <title>alloy</title>
    <meta property="og:title" content="alloy" />
    <!-- /alloy:head -->
  </head>
  <body nonce-check="__ALLOY_CSP_NONCE__">
    <!-- alloy:bootstrap -->
    <script type="module" src="/assets/app-abc123.js"></script>
  </body>
</html>
`

const secret = "TOP SECRET OUTSIDE DIST"

// writeDist builds a web build in a temporary directory, with a file beside
// it that traversal attempts aim for.
func writeDist(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	files := map[string]string{
		"index.html":              testIndex,
		"logo.png":                "PNG-LOGO",
		"logo.svg":                "<svg>logo</svg>",
		"logo.svg.br":             "BR-SVG",
		"robots.txt":              "User-agent: *",
		"alloy-wordmark.svg":      "<svg>wordmark</svg>",
		"assets/app-abc123.js":    strings.Repeat("console.log(1);", 100),
		"assets/app-abc123.js.br": "BR-JS",
		"assets/app-abc123.js.gz": "GZ-JS!",
		"assets/style-1.css":      "body{}",
		"assets/style-1.css.gz":   "GZ-CSS",
		"assets/data.json":        `{"a":1}`,
		"assets/page.html":        "<p>x</p>",
		"assets/mod.mjs":          "export{}",
		"assets/img.png":          "PNG",
		"assets/img.jpg":          "JPG",
		"assets/img.jpeg":         "JPEG",
		"assets/icon.svg":         "<svg/>",
		"assets/img.webp":         "WEBP",
		"assets/fav.ico":          "ICO",
		"assets/notes.txt":        "notes",
		"assets/font.woff2":       "WOFF2",
		"assets/font.woff":        "WOFF",
		"assets/site.webmanifest": "{}",
		"assets/blob.bin":         "BIN",
		"assets/archive.tar.gz":   "TARGZ",
		"assets/nested/deep-1.js": "deep",
	}
	for name, content := range files {
		path := filepath.Join(dist, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte(secret), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dist, "assets", "dir.js"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dist
}

type fakeClips map[string]*linkpreview.Clip

func (f fakeClips) PreviewClip(_ context.Context, id string) (*linkpreview.Clip, error) {
	if id == "not-a-uuid" {
		return nil, errors.New(`invalid input syntax for type uuid: "not-a-uuid"`)
	}
	return f[id], nil
}

type fakeInstance struct {
	gate   bool
	config string
}

func (f *fakeInstance) RequireAuthToBrowse() bool { return f.gate }
func (f *fakeInstance) PublicAuthConfig(context.Context) ([]byte, error) {
	return []byte(f.config), nil
}

type fakeSessions struct{ data *auth.SessionData }

func (f *fakeSessions) Get(*http.Request) (*auth.SessionData, error) { return f.data, nil }

const visibleID = "11111111-1111-1111-1111-111111111111"

var visibleClip = &linkpreview.Clip{
	ID: visibleID, Title: `</title><script>alert("x")</script> $& $1`, AuthorUsername: "zek",
	Game:      &linkpreview.Game{Slug: "cs2", Name: "Counter-Strike 2"},
	MediaKind: "video", Width: 1920, Height: 1080, ThumbKey: "thumb",
	SourceKey: "src", SourceContentType: "video/mp4", SourceCodecs: "avc1.64002a",
}

type fixture struct {
	dist     string
	web      *Web
	instance *fakeInstance
	sessions *fakeSessions
	server   *httptest.Server
	client   *http.Client
}

const testConfig = `{"setupRequired":false,"name":"</script><script>x()</script>","sep":"a` + " " + `b` + " " + `c","dollar":"$&"}`

func newFixture(t testing.TB) *fixture {
	t.Helper()
	f := &fixture{
		dist:     writeDist(t),
		instance: &fakeInstance{config: testConfig},
		sessions: &fakeSessions{},
	}
	w, err := New(Options{
		Dir: f.dist, Production: true, PublicServerURL: "https://alloy.example/ignored/path",
		Clips: fakeClips{visibleID: visibleClip}, Instance: f.instance, Sessions: f.sessions,
	})
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{res.StatusCode, res.Header, string(body)}
}

// raw sends a request line verbatim, so the client cannot clean the path.
func (f *fixture) raw(t *testing.T, target string) response {
	t.Helper()
	conn, err := net.Dial("tcp", f.server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", target)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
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

func TestContentTypes(t *testing.T) {
	f := newFixture(t)
	for path, want := range map[string]string{
		"/assets/page.html":        "text/html; charset=utf-8",
		"/assets/style-1.css":      "text/css; charset=utf-8",
		"/assets/app-abc123.js":    "text/javascript; charset=utf-8",
		"/assets/mod.mjs":          "text/javascript; charset=utf-8",
		"/assets/data.json":        "application/json; charset=utf-8",
		"/assets/img.png":          "image/png",
		"/assets/img.jpg":          "image/jpeg",
		"/assets/img.jpeg":         "image/jpeg",
		"/assets/icon.svg":         "image/svg+xml",
		"/assets/img.webp":         "image/webp",
		"/assets/fav.ico":          "image/x-icon",
		"/assets/notes.txt":        "text/plain; charset=utf-8",
		"/assets/font.woff2":       "font/woff2",
		"/assets/font.woff":        "font/woff",
		"/assets/site.webmanifest": "application/octet-stream",
		"/assets/blob.bin":         "application/octet-stream",
		"/assets/archive.tar.gz":   "application/octet-stream",
		"/assets/nested/deep-1.js": "text/javascript; charset=utf-8",
	} {
		r := f.do(t, "GET", path)
		content, _ := os.ReadFile(filepath.Join(f.dist, filepath.FromSlash(path)))
		if r.status != 200 || r.header.Get("Content-Type") != want || r.body != string(content) {
			t.Errorf("%s: got %d %q %q, want 200 %q", path, r.status, r.header.Get("Content-Type"), r.body, want)
		}
		if got := r.header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("%s: Cache-Control %q", path, got)
		}
		if got := r.header.Get("Content-Length"); got != fmt.Sprint(len(content)) {
			t.Errorf("%s: Content-Length %q, want %d", path, got, len(content))
		}
		for _, absent := range []string{"ETag", "Last-Modified", "Accept-Ranges", "Content-Encoding"} {
			if v := r.header.Get(absent); v != "" {
				t.Errorf("%s: unexpected %s: %q", path, absent, v)
			}
		}
	}

	// Range and conditional headers are ignored.
	r := f.do(t, "GET", "/assets/img.png", "Range", "bytes=0-1", "If-Modified-Since", "Mon, 01 Jan 2124 00:00:00 GMT", "If-None-Match", "*")
	if r.status != 200 || r.body != "PNG" {
		t.Errorf("conditional/range: got %d %q", r.status, r.body)
	}
}

func TestEncodingNegotiation(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		path, accept, encoding, body string
	}{
		{"/assets/app-abc123.js", "", "", strings.Repeat("console.log(1);", 100)},
		{"/assets/app-abc123.js", "gzip, deflate, br", "br", "BR-JS"},
		{"/assets/app-abc123.js", "gzip", "gzip", "GZ-JS!"},
		{"/assets/app-abc123.js", "BR", "br", "BR-JS"},
		{"/assets/app-abc123.js", "br;q=0, gzip", "gzip", "GZ-JS!"},
		{"/assets/app-abc123.js", "br;q=0.0, gzip;q=0", "", strings.Repeat("console.log(1);", 100)},
		{"/assets/app-abc123.js", "br;q=0.001", "br", "BR-JS"},
		{"/assets/app-abc123.js", "gzip;q=1, br;q=0.1", "br", "BR-JS"}, // q-values do not rank
		{"/assets/app-abc123.js", "br; Q=0, gzip", "gzip", "GZ-JS!"},
		{"/assets/app-abc123.js", "br;q=", "", strings.Repeat("console.log(1);", 100)},
		{"/assets/app-abc123.js", "*", "", strings.Repeat("console.log(1);", 100)},
		{"/assets/app-abc123.js", "identity", "", strings.Repeat("console.log(1);", 100)},
		{"/assets/app-abc123.js", "br ;q=1", "", strings.Repeat("console.log(1);", 100)},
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
		if ct := r.header.Get("Content-Type"); ct != contentType(tc.path) {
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

	// A variant is not served on its own, but a .gz without a
	// precompressible base is an ordinary file.
	assertNotFound(t, "direct .br", f.do(t, "GET", "/assets/app-abc123.js.br"))
	assertNotFound(t, "direct .gz", f.do(t, "GET", "/assets/style-1.css.gz"))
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
		if err := f.web.Serve(rec, req); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 404 || rec.Body.String() != "404 Not Found" {
			t.Errorf("Serve(%s) = %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestStaticFiles(t *testing.T) {
	f := newFixture(t)
	for path, want := range map[string]struct{ ct, body string }{
		"/logo.png":    {"image/png", "PNG-LOGO"},
		"/favicon.ico": {"image/png", "PNG-LOGO"},
		"/logo.svg":    {"image/svg+xml", "<svg>logo</svg>"},
		"/robots.txt":  {"text/plain; charset=utf-8", "User-agent: *"},
	} {
		r := f.do(t, "GET", path)
		if r.status != 200 || r.header.Get("Content-Type") != want.ct || r.body != want.body || r.header.Get("Cache-Control") != "public, max-age=86400" {
			t.Errorf("%s: got %d %q %q %q", path, r.status, r.header.Get("Content-Type"), r.header.Get("Cache-Control"), r.body)
		}
	}
	if got := f.do(t, "GET", "/robots.txt").header.Values("Vary"); strings.Join(got, ",") != "Origin,Accept-Encoding" {
		t.Errorf("robots.txt Vary %q", got)
	}
	assertNotFound(t, "missing apple-touch-icon", f.do(t, "GET", "/apple-touch-icon.png"))
	for _, path := range []string{"/index.html", "/alloy-wordmark.svg", "/logo.png/", "/robots.txt/x"} {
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
		if strings.Contains(r.body, "__ALLOY_CSP_NONCE__") || strings.Contains(r.body, "alloy:bootstrap") {
			t.Error("marker left in document")
		}
		// The default head stays, markers included.
		if !strings.Contains(r.body, "<!-- alloy:head -->\n    <title>alloy</title>") {
			t.Error("default head missing")
		}
		wantScript := `<script nonce="` + nonce + `">globalThis.__ALLOY_PUBLIC_CONFIG__=` +
			`{"setupRequired":false,"name":"</script><script>x()</script>","sep":"a b c","dollar":"$&"}` +
			`</script>` + "\n    " + `<script type="module"`
		if !strings.Contains(r.body, wantScript) {
			t.Errorf("bootstrap script missing:\n%s", r.body)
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

	// /health and /.well-known/alloy without mounted routes get the plain 404.
	for _, path := range []string{"/health", "/.well-known/alloy"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		if err := f.web.Serve(rec, req); err != nil || rec.Code != 404 || rec.Body.String() != "404 Not Found" {
			t.Errorf("%s without route: %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestClipHead(t *testing.T) {
	f := newFixture(t)
	wantHead := string(linkpreview.AppendHead(nil, visibleClip, "https://alloy.example"))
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
		if strings.Contains(r.body, "<title>alloy</title>") || strings.Contains(r.body, "alloy:head") {
			t.Errorf("%s: default head region left", path)
		}
		// The hostile title is escaped everywhere, and $& stays literal.
		if strings.Contains(r.body, `<script>alert`) || !strings.Contains(r.body, `<title>&lt;/title&gt;&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt; $&amp; $1 | alloy</title>`) {
			t.Errorf("%s: title not escaped:\n%s", path, r.body)
		}
		if !strings.Contains(r.body, `<meta property="og:url" content="https://alloy.example/games/cs2/clips/`+visibleID+`" />`) {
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
		if r.status != 200 || !strings.Contains(r.body, "<!-- alloy:head -->\n    <title>alloy</title>") || strings.Contains(r.body, "og:site_name") {
			t.Errorf("%s: want default head, got %d\n%s", path, r.status, r.body)
		}
	}
}

func TestSignInGate(t *testing.T) {
	f := newFixture(t)
	f.instance.gate = true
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
	if err := os.Remove(filepath.Join(f.dist, "assets", "img.png")); err != nil {
		t.Fatal(err)
	}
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
			if err := f.web.Serve(rec, req); err != nil {
				t.Fatal(err)
			}
			if rec.Code != 404 || rec.Body.String() != "404 Not Found" || rec.Header().Get("Content-Type") != "text/plain; charset=UTF-8" {
				t.Errorf("%s %s: %d %q", method, path, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestNew(t *testing.T) {
	deps := Options{Clips: fakeClips{}, Instance: &fakeInstance{}, Sessions: &fakeSessions{}}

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
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	deps.Dir = dir
	if w, err := New(deps); w == nil || err != nil {
		t.Errorf("minimal build: %v %v", w, err)
	}
}

func TestCompileShell(t *testing.T) {
	render := func(html, head string) string {
		tpl := compileShell(html)
		var buf bytes.Buffer
		tpl.render(&buf, "N", []byte(head), []byte(`{"a":"<"}`))
		return buf.String()
	}
	cases := []struct{ name, html, head, want string }{
		{"no markers", "<p>x</p>", "H", "<p>x</p>"},
		{"head without close keeps defaults", "<!-- alloy:head -->d", "H", "<!-- alloy:head -->d"},
		{"first region, shortest", "a<!-- alloy:head -->1<!-- /alloy:head -->b<!-- alloy:head -->2<!-- /alloy:head -->", "H",
			"aHb<!-- alloy:head -->2<!-- /alloy:head -->"},
		{"empty head keeps region", "<!-- alloy:head -->1<!-- /alloy:head -->", "", "<!-- alloy:head -->1<!-- /alloy:head -->"},
		{"first bootstrap only", "<!-- alloy:bootstrap --><!-- alloy:bootstrap -->", "",
			`<script nonce="N">globalThis.__ALLOY_PUBLIC_CONFIG__={"a":"<"}</script><!-- alloy:bootstrap -->`},
		{"bootstrap inside replaced head moves to the next one",
			"<!-- alloy:head --><!-- alloy:bootstrap --><!-- /alloy:head -->|<!-- alloy:bootstrap -->", "H",
			`H|<script nonce="N">globalThis.__ALLOY_PUBLIC_CONFIG__={"a":"<"}</script>`},
		{"nonce everywhere, not in head", "__ALLOY_CSP_NONCE__<!-- alloy:head -->__ALLOY_CSP_NONCE__<!-- /alloy:head -->__ALLOY_CSP_NONCE____ALLOY_CSP_NONCE__", "__ALLOY_CSP_NONCE__",
			"N__ALLOY_CSP_NONCE__NN"},
	}
	for _, tc := range cases {
		if got := render(tc.html, tc.head); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAppendScriptJSON(t *testing.T) {
	in := `{"a":"</script>","b":"` + "x y z" + `","c":"é>& "}`
	want := `{"a":"</script>","b":"x y z","c":"é>& "}`
	if got := string(AppendScriptJSON(nil, []byte(in))); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// Truncated sequences at the end are copied as is.
	if got := string(AppendScriptJSON(nil, []byte{'a', 0xE2, 0x80})); got != "a\xE2\x80" {
		t.Errorf("truncated: %q", got)
	}
}

func TestAcceptedEncodings(t *testing.T) {
	for header, want := range map[string][2]bool{
		"":                    {false, false},
		"br":                  {true, false},
		"gzip, br":            {true, true},
		" Gzip;q=0.5 ,BR;q=1": {true, true},
		// The coding is not trimmed before ';'.
		"gzip ;q=1, br":  {true, false},
		"br;q=0":         {false, false},
		"br;q=0.000":     {false, false},
		"br;level=1;q=0": {false, false},
		"br;q=0;q=1":     {false, false},
		"br;q=1;q=0":     {true, false},
		"br;q=abc":       {true, false},
		"x-gzip":         {false, false},
		"gzip;q=0, gzip": {false, true},
	} {
		br, gzip := acceptedEncodings(header)
		if [2]bool{br, gzip} != want {
			t.Errorf("acceptedEncodings(%q) = %v %v, want %v", header, br, gzip, want)
		}
	}
}

func TestDeviceContentPolicies(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		path, kind, status string
		consent, media     bool
	}{
		{"/device/authorize", "web", "active", true, false},
		{"/device/authorize", "device", "active", true, false},
		{"/login", "web", "active", false, false},
		{"/library", "web", "active", false, false},
		{"/library", "device", "disabled", false, false},
		{"/", "device", "active", false, true},
	} {
		f.sessions.data = &auth.SessionData{User: auth.User{Status: tc.status}, Session: auth.Session{ClientKind: tc.kind}}
		r := f.do(t, "GET", tc.path)
		csp := r.header.Get("Content-Security-Policy")
		if strings.Contains(csp, "http://127.0.0.1:*/callback") != tc.consent ||
			strings.Contains(csp, "frame-ancestors 'none'") != tc.consent ||
			strings.Contains(csp, "img-src 'self' http://127.0.0.1:*/thumbnail/ http://127.0.0.1:*/media/") != tc.media ||
			strings.Contains(csp, "media-src 'self' http://127.0.0.1:*/media/") != tc.media ||
			strings.Contains(csp, "http://127.0.0.1:*/export/") ||
			!strings.Contains(csp, "connect-src 'self';") ||
			!strings.Contains(csp, "script-src 'self' 'nonce-") {
			t.Errorf("%+v: %s", tc, csp)
		}
		if (tc.consent || tc.media) && r.header.Get("Cache-Control") != "private, no-store" {
			t.Errorf("device response is cacheable: %+v", tc)
		}
	}
}
