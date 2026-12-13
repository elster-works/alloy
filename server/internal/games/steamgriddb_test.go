package games

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSGDB is a scripted SteamGridDB: each path (without the /api/v2 root)
// maps to a handler, and every request is counted.
type fakeSGDB struct {
	t        *testing.T
	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	requests map[string]int
	server   *httptest.Server
}

func newFakeSGDB(t *testing.T) *fakeSGDB {
	f := &fakeSGDB{t: t, routes: map[string]http.HandlerFunc{}, requests: map[string]int{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		path := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v2")
		f.mu.Lock()
		f.requests[path]++
		handler := f.routes[path]
		f.mu.Unlock()
		if handler == nil {
			// SteamGridDB answers unknown games and empty listings with 404.
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSGDB) handle(path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = handler
}

func (f *fakeSGDB) data(path, data string) {
	f.handle(path, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"success":true,"data":%s}`, data)
	})
}

func (f *fakeSGDB) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[path]
}

func (f *fakeSGDB) client(opts ClientOptions) *Client {
	opts.APIKey = "test-key"
	opts.BaseURL = f.server.URL + "/api/v2"
	return NewClient(opts)
}

func TestClientSearchDecodesAndCaches(t *testing.T) {
	fake := newFakeSGDB(t)
	fake.data("/search/autocomplete/Half-Life%3A%20Alyx", `[
		{"id": 1, "name": "Half-Life: Alyx", "release_date": 1584662400, "types": ["steam"], "verified": true},
		{"id": 2, "name": "Half-Life: Alyx Mod"}
	]`)
	client := fake.client(ClientOptions{})

	results, err := client.Search(context.Background(), "Half-Life: Alyx")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 || results[0].ID != 1 || results[0].Name != "Half-Life: Alyx" ||
		results[0].ReleaseDate == nil || *results[0].ReleaseDate != 1584662400 ||
		results[0].Verified == nil || !*results[0].Verified || len(results[0].Types) != 1 {
		t.Fatalf("results = %+v", results)
	}
	if results[1].ReleaseDate != nil || results[1].Types != nil || results[1].Verified != nil {
		t.Fatalf("optional fields of second result = %+v", results[1])
	}
	if _, err := client.Search(context.Background(), "Half-Life: Alyx"); err != nil {
		t.Fatalf("second Search: %v", err)
	}
	if n := fake.count("/search/autocomplete/Half-Life%3A%20Alyx"); n != 1 {
		t.Fatalf("upstream requests = %d, want 1 (cached)", n)
	}
}

func TestClientNotFoundIsCachedAsNothing(t *testing.T) {
	fake := newFakeSGDB(t)
	client := fake.client(ClientOptions{})
	for range 2 {
		detail, err := client.Game(context.Background(), 42)
		if err != nil || detail != nil {
			t.Fatalf("Game = %v, %v; want nil, nil", detail, err)
		}
	}
	if n := fake.count("/games/id/42"); n != 1 {
		t.Fatalf("upstream requests = %d, want 1", n)
	}
	// A success envelope without data also means "nothing there".
	fake.handle("/heroes/game/42", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query(); got.Get("dimensions") != heroDimensions || got.Get("nsfw") != "false" || got.Get("humor") != "false" {
			t.Errorf("hero listing query = %v", got)
		}
		fmt.Fprint(w, `{"success":true}`)
	})
	assets, err := client.Assets(context.Background(), 42, RoleHero, false)
	if err != nil || len(assets) != 0 {
		t.Fatalf("Assets = %v, %v", assets, err)
	}
}

func TestClientAssetsFresh(t *testing.T) {
	fake := newFakeSGDB(t)
	fake.data("/icons/game/7", `[{"id": 9, "url": "https://cdn2.steamgriddb.com/icon/a.png", "width": 256, "style": "official"}]`)
	client := fake.client(ClientOptions{})
	ctx := context.Background()
	for _, fresh := range []bool{false, false, true} {
		assets, err := client.Assets(ctx, 7, RoleIcon, fresh)
		if err != nil || len(assets) != 1 || assets[0].URL != "https://cdn2.steamgriddb.com/icon/a.png" ||
			assets[0].Width == nil || *assets[0].Width != 256 || assets[0].Height != nil {
			t.Fatalf("Assets = %+v, %v", assets, err)
		}
	}
	if n := fake.count("/icons/game/7"); n != 2 {
		t.Fatalf("upstream requests = %d, want 2 (one cached, one fresh)", n)
	}
}

func TestClientErrorClassification(t *testing.T) {
	tests := []struct {
		name        string
		handler     http.HandlerFunc
		status      int
		unavailable bool
		message     string
	}{
		{"server error", statusHandler(http.StatusInternalServerError), 500, true, "SteamGridDB responded 500 Internal Server Error"},
		{"bad gateway", statusHandler(http.StatusBadGateway), 502, true, "SteamGridDB responded 502"},
		{"rejected key", statusHandler(http.StatusUnauthorized), 401, true, "401"},
		{"forbidden key", statusHandler(http.StatusForbidden), 403, true, "403"},
		{"bad request", statusHandler(http.StatusBadRequest), 400, false, "400"},
		{"rate limited", statusHandler(http.StatusTooManyRequests), 429, false, "429"},
		{"error envelope", bodyHandler(`{"success":false,"errors":["bad id","nope"]}`), 200, false, "SteamGridDB error: bad id, nope"},
		{"error envelope without errors", bodyHandler(`{"success":false}`), 200, false, "SteamGridDB error: unknown error"},
		{"invalid json", bodyHandler(`{"success":`), 200, false, "SteamGridDB returned invalid JSON"},
		{"not json", bodyHandler(`<html>`), 200, false, "SteamGridDB returned invalid JSON"},
		{"missing success", bodyHandler(`{"data":[]}`), 200, false, "Unexpected SteamGridDB response shape"},
		{"wrong data shape", bodyHandler(`{"success":true,"data":{"id":1}}`), 200, false, "Unexpected SteamGridDB response data"},
		{"null data", bodyHandler(`{"success":true,"data":null}`), 200, false, "Unexpected SteamGridDB response data"},
		{"missing name", bodyHandler(`{"success":true,"data":[{"id":1}]}`), 200, false, "Unexpected SteamGridDB response data"},
		{"too large", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"success":true,"data":[{"id":1,"name":"`)
			w.Write([]byte(strings.Repeat("a", maxResponseBytes)))
			fmt.Fprint(w, `"}]}`)
		}, 200, false, "SteamGridDB response exceeds the size limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeSGDB(t)
			fake.handle("/search/autocomplete/x", tt.handler)
			client := fake.client(ClientOptions{})
			_, err := client.Search(context.Background(), "x")
			assertUpstream(t, err, tt.status, tt.unavailable, tt.message)
			// Errors are not cached: the next caller asks again.
			client.Search(context.Background(), "x") //nolint:errcheck
			if n := fake.count("/search/autocomplete/x"); n != 2 {
				t.Fatalf("upstream requests = %d, want 2", n)
			}
		})
	}
}

func statusHandler(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }
}

func bodyHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }
}

func assertUpstream(t *testing.T, err error, status int, unavailable bool, message string) {
	t.Helper()
	var upstream *UpstreamError
	if !errors.As(err, &upstream) {
		t.Fatalf("err = %v, want *UpstreamError", err)
	}
	if upstream.Status != status || upstream.Unavailable != unavailable || !strings.Contains(upstream.Message, message) {
		t.Fatalf("err = %+v, want status %d unavailable %v message containing %q", upstream, status, unavailable, message)
	}
	apiErr := upstream.HTTPError()
	wantStatus, wantCode := 502, "upstream_error"
	if unavailable {
		wantStatus, wantCode = 503, "upstream_unavailable"
	}
	if apiErr.Status != wantStatus || apiErr.Code != wantCode {
		t.Fatalf("HTTPError = %d %s, want %d %s", apiErr.Status, apiErr.Code, wantStatus, wantCode)
	}
	if mapped, ok := UpstreamHTTPError(fmt.Errorf("wrapped: %w", err)).(interface{ Error() string }); !ok || !strings.Contains(mapped.Error(), wantCode) {
		t.Fatalf("UpstreamHTTPError = %v", mapped)
	}
}

func TestClientNoResponse(t *testing.T) {
	fake := newFakeSGDB(t)
	client := fake.client(ClientOptions{})
	fake.server.Close()
	_, err := client.Search(context.Background(), "x")
	assertUpstream(t, err, 0, true, "SteamGridDB request failed")
}

func TestClientTimeouts(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	t.Run("headers", func(t *testing.T) {
		fake := newFakeSGDB(t)
		fake.handle("/search/autocomplete/x", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		client := fake.client(ClientOptions{RequestTimeout: 50 * time.Millisecond})
		_, err := client.Search(context.Background(), "x")
		assertUpstream(t, err, 0, true, "timed out")
	})
	t.Run("body", func(t *testing.T) {
		fake := newFakeSGDB(t)
		fake.handle("/search/autocomplete/x", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"success":true,"data":[`)
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		client := fake.client(ClientOptions{RequestTimeout: 50 * time.Millisecond})
		_, err := client.Search(context.Background(), "x")
		assertUpstream(t, err, 0, true, "timed out")
	})
}

func TestClientQueue(t *testing.T) {
	release := make(chan struct{})
	var active, peak atomic.Int32
	fake := newFakeSGDB(t)
	for i := range 4 {
		fake.handle(fmt.Sprintf("/games/id/%d", i+1), func(w http.ResponseWriter, r *http.Request) {
			n := active.Add(1)
			defer active.Add(-1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			<-release
			fmt.Fprintf(w, `{"success":true,"data":{"id":%d,"name":"G"}}`, i+1)
		})
	}
	client := fake.client(ClientOptions{MaxConcurrent: 2, MaxQueued: 1, QueueWaitTimeout: 5 * time.Second})
	ctx := context.Background()

	// Two requests take both slots, a third waits in the one-place queue.
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Go(func() { _, errs[i] = client.Game(ctx, int32(i+1)) })
	}
	waitFor(t, func() bool { return active.Load() == 2 && client.waiting.Load() == 1 })

	// A fourth finds the queue full and fails at once.
	_, err := client.Game(ctx, 4)
	assertUpstream(t, err, 0, true, "SteamGridDB request queue is full")

	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("queued request %d: %v", i, err)
		}
	}
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency = %d, want 2", peak.Load())
	}
}

func TestClientQueueWaitTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	fake := newFakeSGDB(t)
	fake.handle("/games/id/1", func(w http.ResponseWriter, r *http.Request) { <-release })
	client := fake.client(ClientOptions{MaxConcurrent: 1, QueueWaitTimeout: 50 * time.Millisecond, RequestTimeout: 5 * time.Second})
	go client.Game(context.Background(), 1) //nolint:errcheck
	waitFor(t, func() bool { return fake.count("/games/id/1") == 1 })
	_, err := client.Game(context.Background(), 2)
	assertUpstream(t, err, 0, true, "SteamGridDB request queue timed out")
}

func TestClientMergesConcurrentLoads(t *testing.T) {
	release := make(chan struct{})
	fake := newFakeSGDB(t)
	fake.handle("/games/id/5", func(w http.ResponseWriter, r *http.Request) {
		<-release
		fmt.Fprint(w, `{"success":true,"data":{"id":5,"name":"Celeste","release_date":null}}`)
	})
	client := fake.client(ClientOptions{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			detail, err := client.Game(context.Background(), 5)
			if err != nil || detail == nil || detail.Name != "Celeste" {
				t.Errorf("Game = %v, %v", detail, err)
			}
		})
	}
	waitFor(t, func() bool { return fake.count("/games/id/5") == 1 })
	close(release)
	wg.Wait()
	if n := fake.count("/games/id/5"); n != 1 {
		t.Fatalf("upstream requests = %d, want 1", n)
	}
}

func TestEndpointCacheExpiryAndEviction(t *testing.T) {
	now := time.Unix(0, 0)
	cache := newEndpointCache[int](time.Minute, 2, func() time.Time { return now })
	calls := 0
	load := func(key string) int {
		v, _ := cache.load(context.Background(), key, false, func(context.Context) (int, error) {
			calls++
			return calls, nil
		})
		return v
	}
	load("a")
	load("b")
	if load("a") != 1 || calls != 2 {
		t.Fatalf("a not cached")
	}
	load("c") // evicts b, the least recently used
	if load("a") != 1 {
		t.Fatalf("a evicted")
	}
	if load("b"); calls != 4 {
		t.Fatalf("b should have been evicted, calls = %d", calls)
	}
	now = now.Add(time.Minute)
	if load("b"); calls != 5 {
		t.Fatalf("expired entry reused, calls = %d", calls)
	}
}

func TestEncodeURIComponent(t *testing.T) {
	tests := map[string]string{
		"Half-Life: Alyx":    "Half-Life%3A%20Alyx",
		"Tom Clancy's (R6)":  "Tom%20Clancy's%20(R6)",
		"a/b?c&d=e+f#g":      "a%2Fb%3Fc%26d%3De%2Bf%23g",
		"Pokémon":            "Pok%C3%A9mon",
		"_.!~*-":             "_.!~*-",
		"100% Orange Juice":  "100%25%20Orange%20Juice",
		"Ori and the Will ♥": "Ori%20and%20the%20Will%20%E2%99%A5",
	}
	for in, want := range tests {
		if got := encodeURIComponent(in); got != want {
			t.Errorf("encodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCatalogueWithoutKey(t *testing.T) {
	fake := newFakeSGDB(t)
	client := NewClient(ClientOptions{BaseURL: fake.server.URL})
	if results, err := client.Search(t.Context(), "example"); err != nil || len(results) != 0 {
		t.Fatalf("unconfigured search: %v, %v", results, err)
	}
	_, err := client.Game(t.Context(), 42)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || !upstream.Unavailable || len(fake.requests) != 0 {
		t.Fatalf("unconfigured catalogue: %v, requests: %v", err, fake.requests)
	}
}
