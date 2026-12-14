package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// discardWriter is a reusable ResponseWriter. Its ReadFrom stands in for
// net/http's sendfile path and records what it was handed.
type discardWriter struct {
	header http.Header
	status int
	src    io.Reader
}

func (w *discardWriter) Header() http.Header         { return w.header }
func (w *discardWriter) WriteHeader(status int)      { w.status = status }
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

// realisticWeb serves the repository's index.html, about 6 KB, with a
// typical public config.
func realisticWeb(b *testing.B) *Web {
	dist := writeDist(b)
	if index, err := os.ReadFile("../../../web/index.html"); err == nil {
		if err := os.WriteFile(filepath.Join(dist, "index.html"), index, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	w, err := New(Options{
		Dir: dist, PublicServerURL: "https://alloy.example",
		Clips: fakeClips{visibleID: visibleClip},
		PublicAuthConfig: func() identity.PublicAuthConfig {
			return identity.PublicAuthConfig{
				OpenRegistrations: true, PasskeyEnabled: true,
				OIDC:         &identity.PublicOIDCConfig{DisplayName: "Authentik", AllowSignUp: true},
				LoginSplash:  config.LoginSplash{Enabled: true, BlurPx: 8, DarkenOpacity: 0.4},
				AccentColors: config.AccentColors{Light: new("#654abb")},
			}
		},
		Sessions: &fakeSessions{},
	})
	if err != nil {
		b.Fatal(err)
	}
	return w
}

func benchServe(b *testing.B, h *Web, req *http.Request) {
	w := &discardWriter{header: http.Header{}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		clear(w.header)
		if err := h.Serve(w, req); err != nil {
			b.Fatal(err)
		}
	}
	if w.status != http.StatusOK {
		b.Fatalf("status %d", w.status)
	}
}

func BenchmarkShell(b *testing.B) {
	benchServe(b, realisticWeb(b), httptest.NewRequest("GET", "/feed", nil))
}

func BenchmarkShellClipPermalink(b *testing.B) {
	benchServe(b, realisticWeb(b), httptest.NewRequest("GET", "/games/cs2/clips/"+visibleID, nil))
}

func BenchmarkAsset(b *testing.B) {
	req := httptest.NewRequest("GET", "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	benchServe(b, realisticWeb(b), req)
}

func BenchmarkAssetHead(b *testing.B) {
	req := httptest.NewRequest("HEAD", "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	benchServe(b, realisticWeb(b), req)
}
