package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/logx"
)

func TestNegotiateEncoding(t *testing.T) {
	both := []Encoding{Brotli, Gzip}
	for _, tc := range []struct {
		accept    string
		available []Encoding
		want      Encoding
	}{
		{"", both, Identity},
		{"identity", both, Identity},
		{"deflate, zstd, x-gzip", both, Identity},
		{"gzip", both, Gzip},
		{"br", []Encoding{Gzip}, Identity},
		{" GZIP ;Q=0.5", both, Gzip},

		// The highest weight wins, whatever the order of the entries.
		{"br;q=0.1, gzip", both, Gzip},
		{"gzip;q=0.1, br;q=0.2", both, Brotli},
		{"identity, gzip;q=0.9", both, Identity},
		{"identity;q=0.5, gzip;q=0.6", both, Gzip},
		// The server's preference breaks a tie, a coding before none.
		{"gzip, br", both, Brotli},
		{"gzip, br", []Encoding{Gzip, Brotli}, Gzip},
		{"identity, gzip", both, Gzip},

		// q=0 refuses a coding.
		{"gzip;q=0", both, Identity},
		{"br;q=0.000, gzip;q=0.001", both, Gzip},
		{"identity;q=0, gzip;q=0, br;q=0", both, Identity},
		// "*" stands for every coding the header does not name.
		{"*", both, Brotli},
		{"*, br;q=0", both, Gzip},
		{"br;q=0.2, *;q=0.1", both, Brotli},
		{"gzip;q=0.5, *", both, Brotli},
		{"*;q=0", both, Identity},
		{"*;q=0, gzip", both, Gzip},
		{"*, *;q=0", both, Brotli},

		// An unreadable weight refuses the coding.
		{"gzip;q=", both, Identity},
		{"gzip;q=high", both, Identity},
		{"gzip;q=1.5", both, Identity},
		{"gzip;q=-1", both, Identity},
		{"gzip;q=NaN", both, Identity},
		{"gzip;level=9;q=0", both, Identity},
		{",, ;, gzip,", both, Gzip},
	} {
		if got := NegotiateEncoding([]string{tc.accept}, tc.available...); got != tc.want {
			t.Errorf("%q with %v: %s, want %s", tc.accept, tc.available, got, tc.want)
		}
	}
	if got := NegotiateEncoding(nil, both...); got != Identity {
		t.Errorf("no header: %s", got)
	}
	// Repeated fields are one list.
	if got := NegotiateEncoding([]string{"br;q=0.1", "gzip"}, both...); got != Gzip {
		t.Errorf("two fields: %s", got)
	}
}

// API and page responses follow the same rules as the precompressed files.
func TestDynamicResponsesNegotiate(t *testing.T) {
	handler := ObserveWithTimeouts(logx.Discard(), Timeouts{}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		OK(w, strings.Repeat("compressible ", 500)) //nolint:errcheck
	}))
	for accept, want := range map[string]string{
		"":                           "",
		"gzip, br":                   "gzip",
		"*":                          "gzip",
		"br;q=1, gzip;q=0.1":         "gzip",
		"identity, gzip;q=0.5":       "",
		"gzip;q=0":                   "",
		"*;q=0":                      "",
		"gzip;q=0.2, identity;q=0.1": "gzip",
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Accept-Encoding", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Content-Encoding"); got != want {
			t.Errorf("%q: Content-Encoding %q, want %q", accept, got, want)
		}
		if got := rec.Header().Get("Vary"); want != "" && got != "Accept-Encoding" {
			t.Errorf("%q: Vary %q", accept, got)
		}
	}
}
