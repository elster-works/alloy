// Package web serves everything outside /api: the built web app's hashed
// assets, a few fixed static files, and the app shell (index.html with a
// per-request CSP nonce, the public config, and link-preview tags on clip
// permalinks). The contract is api/web-serving.md.
//
// The directory is indexed once at startup. Requests are answered from that
// index, so request paths never reach the filesystem. A file added to the
// build after startup is not served until restart; this matches index.html,
// which is also read once, and a deploy restarts the server.
package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/web/linkpreview"
)

// ClipPreviews loads clips for link previews.
type ClipPreviews interface {
	// PreviewClip returns the clip with this id as an anonymous visitor sees
	// it, or nil when there is no such clip or an anonymous visitor may not
	// see it (status not ready, privacy private, author disabled). id is the
	// raw path segment and may be anything, including not a UUID; returning
	// an error for that is fine, errors are logged and treated as nil.
	PreviewClip(ctx context.Context, id string) (*linkpreview.Clip, error)
}

// Instance supplies the instance settings the app shell needs.
type Instance interface {
	// RequireAuthToBrowse reports whether anonymous visitors are sent to
	// /login.
	RequireAuthToBrowse() bool
	// PublicAuthConfig returns the compact JSON of the public auth config,
	// the same object as the body of the getAuthConfig operation. It is
	// injected into every page, so it should be cheap (cached).
	PublicAuthConfig(ctx context.Context) ([]byte, error)
}

// Sessions looks up the signed-in user; *auth.Sessions implements it.
type Sessions interface {
	// Get returns the session and account, or nil when signed out.
	Get(r *http.Request) (*auth.SessionData, error)
}

// Options configures New.
type Options struct {
	// Dir is the web build directory (env.WebDistDir), relative to the
	// working directory or absolute. Empty serves no web app.
	Dir        string
	Production bool
	// PublicServerURL is env.PublicServerURL; absolute URLs written into
	// pages use its origin.
	PublicServerURL string
	Clips           ClipPreviews
	Instance        Instance
	Sessions        Sessions
}

// Web serves the built web app. A nil *Web serves nothing.
type Web struct {
	origin   string
	assets   map[string]*file
	static   map[string]*file
	shell    shellTemplate
	clips    ClipPreviews
	instance Instance
	sessions Sessions
}

// New loads the web build. It returns nil, nil when there is nothing to
// serve: no directory configured, or no index.html outside production (the
// Vite dev server serves the app then). In production a missing index.html is
// an error, so a broken deploy fails at boot.
func New(opts Options) (*Web, error) {
	if opts.Dir == "" {
		return nil, nil
	}
	dist, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("resolve web build directory: %w", err)
	}
	index, err := os.ReadFile(filepath.Join(dist, "index.html"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrInvalid) {
			return nil, fmt.Errorf("read web build: %w", err)
		}
		if opts.Production {
			return nil, fmt.Errorf("Web build not found at %s; run the web build or set WEB_DIST_DIR.", opts.Dir) //nolint:staticcheck // a sentence for the operator
		}
		return nil, nil
	}
	if opts.Clips == nil || opts.Instance == nil || opts.Sessions == nil {
		return nil, errors.New("web: Clips, Instance and Sessions are required")
	}
	assets, err := indexAssets(dist)
	if err != nil {
		return nil, err
	}
	static, err := indexStatic(dist)
	if err != nil {
		return nil, err
	}
	return &Web{
		origin:   linkpreview.Origin(opts.PublicServerURL),
		assets:   assets,
		static:   static,
		shell:    compileShell(string(index)),
		clips:    opts.Clips,
		instance: opts.Instance,
		sessions: opts.Sessions,
	}, nil
}

// Register makes the web app the router's fallback for every request outside
// /api that matches no route. Register on a nil *Web does nothing.
func (h *Web) Register(r *httpx.Router) {
	if h == nil {
		return
	}
	r.Fallback(h.Serve)
}

// Serve answers one request: hashed assets, the fixed files, or the app
// shell. Methods other than GET and HEAD get the plain-text 404.
func (h *Web) Serve(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeNotFound(w)
		return nil
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/assets/") || path == "/assets" {
		// No app-shell fallback under /assets/: a missing chunk must fail
		// loudly, not parse index.html as JavaScript.
		if f := h.assets[path]; f != nil {
			return serveFile(w, r, f)
		}
		writeNotFound(w)
		return nil
	}
	if f, ok := h.static[path]; ok {
		if f == nil {
			writeNotFound(w)
			return nil
		}
		return serveFile(w, r, f)
	}
	if strings.HasPrefix(path, "/api/") {
		// An unknown API path never returns HTML.
		return httpx.NotFound()
	}
	if path == "/health" {
		writeNotFound(w)
		return nil
	}
	return h.serveShell(w, r)
}

// publicPages stay reachable without a session while sign-in is required to
// browse. Exact paths only.
func publicPage(path string) bool {
	switch path {
	case "/login", "/setup", "/sign-up", "/enroll", "/recover", "/desktop/authorize":
		return true
	}
	return false
}

func (h *Web) serveShell(w http.ResponseWriter, r *http.Request) error {
	path := r.URL.Path
	// The clip head is computed only when something reads it: the gate, or a
	// GET body.
	var head []byte
	headDone := false
	clipHead := func() []byte {
		if !headDone {
			head, headDone = h.clipHead(r.Context(), path), true
		}
		return head
	}

	// The gate and the desktop-only media policy share a session lookup.
	// Requests without a cookie still need no database round trip.
	session, err := h.sessions.Get(r)
	if err != nil {
		return err
	}
	active := session != nil && session.User.Active()
	if !active && h.instance.RequireAuthToBrowse() && !publicPage(path) && len(clipHead()) == 0 {
		w.Header().Set("Location", "/login")
		w.WriteHeader(http.StatusFound)
		return nil
	}

	nonce := newNonce()
	header := w.Header()
	suffix := cspSuffix
	header["Cache-Control"] = noCache
	switch {
	case path == "/desktop/authorize":
		suffix = consentCSPSuffix
		header.Set("X-Frame-Options", "DENY")
		header.Set("Cache-Control", "private, no-store")
	case active && session.Session.ClientKind == "desktop":
		suffix = desktopCSPSuffix
		header.Set("Cache-Control", "private, no-store")
	}
	header.Set("Content-Security-Policy", cspPrefix+nonce+suffix)
	header["Content-Type"] = htmlContentType
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return nil
	}

	config, err := h.instance.PublicAuthConfig(r.Context())
	if err != nil {
		return fmt.Errorf("public auth config: %w", err)
	}
	buf := shellBuffers.Get().(*bytes.Buffer)
	buf.Reset()
	h.shell.render(buf, nonce, clipHead(), config)
	header.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	w.Write(buf.Bytes()) //nolint:errcheck // the client went away
	if buf.Cap() <= maxPooledBuffer {
		shellBuffers.Put(buf)
	}
	return nil
}

// clipHead returns the link-preview tags for a clip permalink whose clip an
// anonymous visitor may see, or nil. Lookup failures are logged, never a 500.
func (h *Web) clipHead(ctx context.Context, path string) []byte {
	id := linkpreview.ClipIDFromPath(path)
	if id == "" {
		return nil
	}
	clip, err := h.clips.PreviewClip(ctx, id)
	if err != nil {
		httpx.Logger(ctx).Error("failed to build clip metadata", "scope", "web", "clip", id, "err", err)
		return nil
	}
	if clip == nil {
		return nil
	}
	// About 1.5 KB with a video; one allocation instead of a growing slice.
	return linkpreview.AppendHead(make([]byte, 0, 2048), clip, h.origin)
}

var (
	htmlContentType = headerValue("text/html; charset=utf-8")
	noCache         = headerValue("no-cache")
	notFoundType    = headerValue("text/plain; charset=UTF-8")
	notFoundLength  = headerValue(strconv.Itoa(len(notFoundBody)))
)

const notFoundBody = "404 Not Found"

// The page CSP is httpx's, with a nonce. Split once around the nonce so a
// request concatenates instead of searching and replacing.
var cspPrefix, cspSuffix = func() (string, string) {
	csp := httpx.CSPWithNonce("\x00")
	i := strings.IndexByte(csp, 0)
	return csp[:i], csp[i+1:]
}()

// Chromium applies form-action to redirects too. Only the confirmation
// document needs to reach the desktop's callback.
var consentCSPSuffix = strings.NewReplacer(
	"frame-ancestors 'self'", "frame-ancestors 'none'",
	"form-action 'self'", "form-action 'self' http://127.0.0.1:*/callback",
).Replace(cspSuffix)

// The selected desktop serves token-protected captures on a random port.
// Keep loopback access to those paths and leave script-src untouched.
var desktopCSPSuffix = strings.NewReplacer(
	"img-src 'self'", "img-src 'self' http://127.0.0.1:*/thumbnail/ http://127.0.0.1:*/media/",
	"media-src 'self'", "media-src 'self' http://127.0.0.1:*/media/",
	"connect-src 'self'", "connect-src 'self' http://127.0.0.1:*/media/ http://127.0.0.1:*/export/",
).Replace(cspSuffix)

// writeNotFound is the plain-text 404 for paths outside /api.
func writeNotFound(w http.ResponseWriter) {
	header := w.Header()
	header["Content-Type"] = notFoundType
	header["Content-Length"] = notFoundLength
	w.WriteHeader(http.StatusNotFound)
	w.Write([]byte(notFoundBody)) //nolint:errcheck
}
