package auth_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// benchWriter stands in for net/http's response: a fresh header map per
// request, like the real one, and a body that goes nowhere.
type benchWriter struct {
	header http.Header
	status int
}

func (w *benchWriter) Header() http.Header         { return w.header }
func (w *benchWriter) WriteHeader(status int)      { w.status = status }
func (w *benchWriter) Write(b []byte) (int, error) { return len(b), nil }

// chain mirrors server.(*App).Handler: the middleware every request passes
// through, in the same order. Observe provides the session slot.
func chain(router *httpx.Router) http.Handler {
	origins := []string{"http://localhost:2552"}
	var h http.Handler = router
	h = httpx.PrivateByDefault(h)
	h = httpx.CSRF(origins, h)
	h = httpx.SecureHeaders(h)
	h = httpx.CORS(origins, h)
	h = httpx.ObserveWithTimeouts(logx.NewWriter(io.Discard, true), httpx.DefaultTimeouts, h)
	return h
}

func benchChain(b *testing.B, h http.Handler, req *http.Request, want int) {
	b.Helper()
	w := &benchWriter{}
	b.ReportAllocs()
	for b.Loop() {
		w.header = make(http.Header)
		w.status = 0
		h.ServeHTTP(w, req)
	}
	if w.status != want {
		b.Fatalf("status %d, want %d", w.status, want)
	}
}

func benchRouter(sessions *auth.Sessions) *httpx.Router {
	r := httpx.NewRouter("/api/v1")
	r.Mount("GET /health", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"status": "ok"})
	})
	r.Handle("whoami", "GET", "/whoami", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"id": auth.ViewerID(r)})
	}, httpx.Use(sessions.RequireActive()))
	r.Handle("anon", "GET", "/anon", func(w http.ResponseWriter, r *http.Request) error {
		id, err := sessions.ReadViewerID(r)
		if err != nil {
			return err
		}
		return httpx.OK(w, map[string]string{"id": id})
	})
	return r
}

// The browser headers a typical page request carries; header parsing and
// cookie lookup scale with them.
func browserRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	return req
}

func BenchmarkChainHealth(b *testing.B) {
	sessions := auth.NewSessions(nil, httpx.NewClientIPResolver(nil, logx.Discard()), false)
	benchChain(b, chain(benchRouter(sessions)), httptest.NewRequest("GET", "/health", nil), 200)
}

func BenchmarkChainAnonymousAPI(b *testing.B) {
	sessions := auth.NewSessions(nil, httpx.NewClientIPResolver(nil, logx.Discard()), false)
	req := browserRequest("GET", "/api/v1/anon")
	req.Header.Set("Cookie", "theme=dark; funkbild_is_authenticated=false")
	benchChain(b, chain(benchRouter(sessions)), req, 200)
}

func BenchmarkChainSession(b *testing.B) {
	pool := testutil.DB(b)
	sessions := testutil.Sessions(pool)
	user := testutil.CreateUser(b, pool, testutil.UserOptions{})
	cookie := testutil.SessionCookie(b, pool, user.ID)
	req := browserRequest("GET", "/api/v1/whoami")
	req.Header.Set("Cookie", "theme=dark; funkbild_is_authenticated=true; "+cookie.Name+"="+cookie.Value)
	benchChain(b, chain(benchRouter(sessions)), req, 200)
}
