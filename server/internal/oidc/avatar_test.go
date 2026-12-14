package oidc

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestAvatarGuard(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/PNG; charset=binary")
		w.Write([]byte("\x89PNG fake")) //nolint:errcheck
	})
	mux.HandleFunc("/to-private", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.2:9/a.png", http.StatusFound)
	})
	mux.HandleFunc("/to-self", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/a.png", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctx := t.Context()
	guarded := NewAvatarFetcher(false)

	// The test server listens on loopback: refused whether named by IP or
	// by a hostname that resolves to it (checked at dial time, after DNS).
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	for _, target := range []string{srv.URL + "/a.png", "http://localhost" + port + "/a.png", "http://[::ffff:127.0.0.1]" + port + "/a.png"} {
		if _, err := guarded.Fetch(ctx, target, io.Discard, 1024); !errors.Is(err, ErrNonPublicAddress) {
			t.Errorf("Fetch(%s) = %v, want ErrNonPublicAddress", target, err)
		}
	}

	// Redirects are refused outright while the guard is on.
	trustLoopback := newAvatarFetcher(false, func(a netip.Addr) bool { return a == netip.MustParseAddr("127.0.0.1") })
	if _, err := trustLoopback.Fetch(ctx, srv.URL+"/to-self", io.Discard, 1024); err == nil || !strings.Contains(err.Error(), "redirect refused") {
		t.Errorf("redirect followed: %v", err)
	}
	// Even a fetcher that follows redirects re-checks each hop's dialled
	// address: 127.0.0.1 stands in for a public host, 127.0.0.2 is private.
	following := newAvatarFetcher(true, func(a netip.Addr) bool { return a == netip.MustParseAddr("127.0.0.1") })
	if _, err := following.Fetch(ctx, srv.URL+"/to-private", io.Discard, 1024); !errors.Is(err, ErrNonPublicAddress) {
		t.Errorf("redirect to a private address = %v, want ErrNonPublicAddress", err)
	}

	// The allow flag permits private addresses and follows redirects.
	open := NewAvatarFetcher(true)
	if _, err := open.Fetch(ctx, srv.URL+"/a.png", io.Discard, 4); err == nil || !strings.Contains(err.Error(), "exceeds byte limit") {
		t.Errorf("avatar limit: %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "gopher://x/", "not a url", "http:///missing-host"} {
		if _, err := open.Fetch(ctx, bad, io.Discard, 1024); err == nil {
			t.Errorf("Fetch(%q) succeeded", bad)
		}
	}
	for _, path := range []string{"/a.png", "/to-self"} {
		var body bytes.Buffer
		a, err := open.Fetch(ctx, srv.URL+path, &body, 1024)
		if err != nil {
			t.Fatalf("allowed Fetch(%s): %v", path, err)
		}
		if a.ContentType != "image/png" || a.Size != int64(body.Len()) || body.String() != "\x89PNG fake" {
			t.Fatalf("avatar = %q %q", a.ContentType, body.Bytes())
		}
	}
}

func TestIsPublicAddress(t *testing.T) {
	cases := map[string]bool{
		"::ffff:8.8.8.8":       true,
		"10.1.2.3":             false,
		"::ffff:127.0.0.1":     false,
		"fd00::1":              false,
		"224.0.0.1":            false,
		"ff02::1":              false,
		"255.255.255.255":      false,
		"198.18.0.1":           false,
		"192.0.0.8":            false,
		"2001:4860:4860::8888": true,
	}
	for in, want := range cases {
		if got := IsPublicAddress(netip.MustParseAddr(in)); got != want {
			t.Errorf("IsPublicAddress(%s) = %v, want %v", in, got, want)
		}
	}
}
