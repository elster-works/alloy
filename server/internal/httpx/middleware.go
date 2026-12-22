package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

type contextKey int

const requestKey contextKey = iota

// request is everything the middleware chain keeps per request, allocated
// once by Observe: the request id, the status recorder handed down the chain,
// PrivateByDefault's writer and the session package's lookup cache. One
// allocation and one context value replace a context value, a request copy
// and a writer per middleware.
type request struct {
	status   statusWriter
	cache    cacheDefaultWriter
	body     deadlineBody
	id       string
	idHeader [1]string
	log      *slog.Logger
	session  any
	// access is the rule of the matched operation, set by the router.
	access *Access
	// conn moves the connection's deadlines; nil when the writer cannot
	// (an httptest.ResponseRecorder).
	conn     connDeadlines
	timeouts *Timeouts
}

func requestFrom(ctx context.Context) *request {
	req, _ := ctx.Value(requestKey).(*request)
	return req
}

// RequestID returns the id assigned to the request, or "".
func RequestID(ctx context.Context) string {
	if req := requestFrom(ctx); req != nil {
		return req.id
	}
	return ""
}

// Logger returns the request-scoped logger, which tags records with the
// request id.
func Logger(ctx context.Context) *slog.Logger { return logger(ctx) }

// logger builds the request logger on demand: only error paths log through
// it, so most requests never pay for the extra handler.
func logger(ctx context.Context) *slog.Logger {
	if req := requestFrom(ctx); req != nil {
		return req.log.With("req", req.id)
	}
	return slog.Default()
}

// SessionSlot returns the per-request slot the session package caches its
// lookup in, or nil outside Observe. Only internal/auth uses it; the value is
// opaque here because httpx cannot import auth.
func SessionSlot(ctx context.Context) *any {
	if req := requestFrom(ctx); req != nil {
		return &req.session
	}
	return nil
}

// armDeadlines sets the response backstop and, for a request with a body,
// the fixed body deadline; the router switches upload routes to the
// progress rule. net/http clears both deadlines between requests on a
// connection, so nothing carries over to the next one.
func armDeadlines(req *request, r *http.Request, now time.Time) {
	t := req.timeouts
	if t.Response > 0 {
		req.conn.SetWriteDeadline(now.Add(t.Response)) //nolint:errcheck // a dead connection fails the first write
	}
	if r.Body == nil || r.Body == http.NoBody {
		return
	}
	req.body.conn = req.conn
	req.body.timeouts = t
	if t.Body > 0 {
		req.conn.SetReadDeadline(now.Add(t.Body)) //nolint:errcheck
	}
}

func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func newRequestID() string {
	var raw [4]byte
	rand.Read(raw[:]) //nolint:errcheck // never fails on supported platforms
	return hex.EncodeToString(raw[:])
}

// statusWriter records the status for the access log. It forwards Flush and
// exposes Unwrap so http.ResponseController reaches the real writer (SSE,
// sendfile through io.ReaderFrom).
type statusWriter struct {
	http.ResponseWriter
	status int
	req    *http.Request
}

func (w *statusWriter) AcceptsGzip() bool {
	return w.req != nil && requestAcceptsGzip(w.req)
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ReadFrom keeps net/http's sendfile path: io.Copy from a file to the
// response looks for io.ReaderFrom on the writer it is given.
func (w *statusWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return readFrom(w.ResponseWriter, src)
}

var copyFallbackPool = sync.Pool{
	New: func() any {
		b := make([]byte, 64<<10)
		return &b
	},
}

func readFrom(w http.ResponseWriter, src io.Reader) (int64, error) {
	if rf, ok := w.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	bufPtr := copyFallbackPool.Get().(*[]byte)
	defer copyFallbackPool.Put(bufPtr)
	// Hide any ReadFrom on w so io.CopyBuffer does not recurse.
	return io.CopyBuffer(struct{ io.Writer }{w}, src, *bufPtr)
}

// ObserveWithTimeouts is the outermost wrapper: it assigns the request id
// (reusing a well-formed X-Request-Id), attaches the request logger, writes
// one access log line per request, turns a panic into a logged 500, and
// applies timeouts (DefaultTimeouts in production; tests shorten them).
func ObserveWithTimeouts(log *slog.Logger, timeouts Timeouts, next http.Handler) http.Handler {
	access := log.With("scope", "http").Handler()
	t := &timeouts
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		req := &request{log: log, timeouts: t}
		if conn, ok := w.(connDeadlines); ok {
			req.conn = conn
			armDeadlines(req, r, start)
		}
		id := r.Header.Get("X-Request-Id")
		if !validRequestID(id) {
			id = newRequestID()
		}
		req.id = id
		req.idHeader[0] = id
		// Assigned directly: the key is canonical, and the value array lives
		// in req, so this costs no allocation. len == cap, so a later Add
		// copies instead of writing into req.
		w.Header()["X-Request-Id"] = req.idHeader[:]

		ctx := context.WithValue(r.Context(), requestKey, req)
		r = r.WithContext(ctx)
		if req.body.conn != nil {
			req.body.ReadCloser = r.Body
			r.Body = &req.body
		}

		sw := &req.status
		sw.ResponseWriter = w
		sw.req = r
		defer func() {
			if recovered := recover(); recovered != nil {
				// http.ErrAbortHandler is how a handler deliberately drops
				// the connection; let net/http handle it.
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				logger(ctx).Error("panic in request handler",
					"panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
				if sw.status == 0 {
					WriteError(sw, r, Internal(fmt.Errorf("panic: %v", recovered)))
				}
			}
			if !access.Enabled(ctx, slog.LevelInfo) {
				return
			}
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			// The handler is called directly rather than through
			// Logger.LogAttrs, which spends a runtime.Callers on a source
			// location this handler never prints.
			end := time.Now()
			record := slog.NewRecord(end, slog.LevelInfo, "", 0)
			record.AddAttrs(
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Int64("ms", end.Sub(start).Milliseconds()),
				slog.String("req", id),
			)
			access.Handle(ctx, record) //nolint:errcheck // nowhere to report a failed log write
		}()
		next.ServeHTTP(sw, r)
	})
}

// CORS answers cross-origin requests from the trusted origins, with
// credentials. Other origins get no CORS headers, so browsers block them.
//
// Every response carries Vary: Origin, with or without an Origin header in
// the request: public media is cacheable, and a shared cache must not hand
// a response stored for a request without Origin (so without
// Access-Control-Allow-Origin) to a trusted site's cross-origin request.
//
// A preflight for a write that CSRF would refuse is refused here, so the
// browser reports it before sending the write.
func CORS(trustedOrigins []string, next http.Handler) http.Handler {
	trusted := make(map[string]bool, len(trustedOrigins))
	for _, origin := range trustedOrigins {
		trusted[origin] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		if vary := header["Vary"]; len(vary) == 0 {
			header["Vary"] = varyOrigin
		} else {
			header["Vary"] = append(vary, "Origin")
		}
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		if trusted[origin] {
			header["Access-Control-Allow-Origin"] = []string{origin}
			header["Access-Control-Allow-Credentials"] = allowCredentials
		}
		if requestedMethod := r.Header.Get("Access-Control-Request-Method"); r.Method == http.MethodOptions && requestedMethod != "" {
			crossSite := r.Header.Get("Sec-Fetch-Site") == "cross-site"
			if trusted[origin] && crossSite && isWrite(requestedMethod) {
				WriteError(w, r, crossSiteWrite())
				return
			}
			if trusted[origin] {
				methods := "GET,HEAD,PUT,POST,DELETE,PATCH"
				if crossSite {
					methods = "GET,HEAD"
				}
				header.Set("Access-Control-Allow-Methods", methods)
				if requested := r.Header.Get("Access-Control-Request-Headers"); requested != "" {
					header.Set("Access-Control-Allow-Headers", requested)
					header.Add("Vary", "Access-Control-Request-Headers")
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var allowCredentials = headerValue("true")

// BaseCSP is the Content-Security-Policy of every response that is not an
// app page. Storage is filesystem-only, so media stays same-origin; OAuth
// avatars and game artwork may come from external HTTPS hosts, which is why
// img-src alone allows https:. The web handler replaces it with a variant
// carrying a script nonce (see CSPWithNonce).
const BaseCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob: https:; media-src 'self' blob:; connect-src 'self'; " +
	"font-src 'self'; object-src 'none'; frame-src 'none'; frame-ancestors 'self'; " +
	"base-uri 'self'; form-action 'self'"

// CSPWithNonce is BaseCSP with a script nonce, for the app's HTML pages.
func CSPWithNonce(nonce string) string {
	return strings.Replace(BaseCSP, "script-src 'self'", "script-src 'self' 'nonce-"+nonce+"'", 1)
}

// SecureHeaders sets the security headers of every response. TLS and HSTS are
// the reverse proxy's job. COOP, CORP and Origin-Agent-Cluster stay off so
// OAuth popups and cross-origin media embeds keep working.
//
// Referrer-Policy is same-origin, not no-referrer: the Fetch spec applies the
// referrer policy to the Origin header too, so under no-referrer browsers send
// "Origin: null" even on same-origin POSTs, which the CSRF check would reject.
func SecureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		for _, h := range secureHeaders {
			header[h.key] = h.value
		}
		next.ServeHTTP(w, r)
	})
}

// secureHeaders are assigned straight into the header map: the keys are
// already in canonical form (the form Header.Set would store and net/http
// writes), and the one-element values are shared with len == cap, so a later
// Add or append copies instead of writing into them. Header.Set would
// allocate a slice per header and canonicalize two of the keys on every
// request.
var secureHeaders = [...]struct {
	key   string
	value []string
}{
	{"Content-Security-Policy", headerValue(BaseCSP)},
	{"Referrer-Policy", headerValue("same-origin")},
	{"X-Content-Type-Options", headerValue("nosniff")},
	{"X-Frame-Options", headerValue("SAMEORIGIN")},
}

// headerValue is a shared, immutable header value: assign it into a header
// map only under its canonical key, and never write through it.
func headerValue(v string) []string { return []string{v}[:1:1] }

func isWrite(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// crossSiteWrite explains the refusal that trusting the origin cannot lift.
// Requests from another site would not carry the SameSite=Lax session cookie
// anyway.
func crossSiteWrite() *Error {
	return NewError(http.StatusForbidden, "forbidden",
		"A browser may change data only from a page on the same site as this server, "+
			"even from an origin in TRUSTED_ORIGINS.")
}

// CSRF rejects state-changing requests that do not come from our own pages
// or a trusted origin on the same site. There is no token: the browser attests
// the source.
//
// Sec-Fetch-Site is a forbidden header name (page script can never set it),
// so "same-origin" is proof the request came from our pages. It is checked
// before Origin because browsers serialize Origin as "null" on some
// legitimate same-origin posts.
func CSRF(trustedOrigins []string, next http.Handler) http.Handler {
	trusted := make(map[string]bool, len(trustedOrigins))
	for _, origin := range trustedOrigins {
		trusted[origin] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isWrite(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Header.Get("Sec-Fetch-Site") {
		case "same-origin":
			next.ServeHTTP(w, r)
			return
		case "cross-site":
			WriteError(w, r, crossSiteWrite())
			return
		case "none":
			WriteError(w, r, Forbidden())
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !trusted[origin] {
			WriteError(w, r, NewError(http.StatusForbidden, "forbidden",
				"This origin may not change data. Add it to TRUSTED_ORIGINS if it is on the same site as this server."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// PrivateByDefault makes every API response private and uncacheable unless
// the handler sets its own Cache-Control (public clip media, game artwork,
// avatars). Leaking an authenticated response through a shared cache then
// takes a deliberate act, not an omission.
func PrivateByDefault(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAPIPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		var cw *cacheDefaultWriter
		if req := requestFrom(r.Context()); req != nil && req.cache.ResponseWriter == nil {
			cw = &req.cache
		} else {
			cw = new(cacheDefaultWriter)
		}
		cw.ResponseWriter = w
		next.ServeHTTP(cw, r)
	})
}

var (
	privateNoStore   = headerValue("private, no-store")
	varyCookie       = headerValue("Cookie")
	varyOrigin       = headerValue("Origin")
	varyOriginCookie = []string{"Origin", "Cookie"}[:2:2]
)

type cacheDefaultWriter struct {
	http.ResponseWriter
	applied bool
}

func (w *cacheDefaultWriter) apply() {
	if w.applied {
		return
	}
	w.applied = true
	header := w.Header()
	if len(header["Cache-Control"]) == 0 || header["Cache-Control"][0] == "" {
		header["Cache-Control"] = privateNoStore
		switch vary := header["Vary"]; {
		case len(vary) == 0:
			header["Vary"] = varyCookie
		case len(vary) == 1 && &vary[0] == &varyOrigin[0]:
			// CORS's shared value: swap in the shared pair rather than
			// copy it on every API response.
			header["Vary"] = varyOriginCookie
		default:
			header["Vary"] = append(vary, "Cookie")
		}
	}
}

func (w *cacheDefaultWriter) WriteHeader(status int) {
	w.apply()
	w.ResponseWriter.WriteHeader(status)
}

func (w *cacheDefaultWriter) Write(b []byte) (int, error) {
	w.apply()
	return w.ResponseWriter.Write(b)
}

func (w *cacheDefaultWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *cacheDefaultWriter) ReadFrom(src io.Reader) (int64, error) {
	w.apply()
	return readFrom(w.ResponseWriter, src)
}
