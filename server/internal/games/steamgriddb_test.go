package games

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elster-works/funkbild/server/internal/games/gamestest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func fakeClient(fake *gamestest.SteamGridDB, opts ClientOptions) *Client {
	opts.APIKey = "test-key"
	opts.BaseURL = fake.URL + "/api/v2"
	return NewClient(opts)
}

func TestClientSearchDecodesAndCaches(t *testing.T) {
	fake := gamestest.NewSteamGridDB(t)
	fake.Data("/search/autocomplete/Half-Life%3A%20Alyx%20%2F%20100%25%20%E2%99%A5", `[
		{"id": 1, "name": "Half-Life: Alyx", "release_date": 1584662400, "types": ["steam"], "verified": true},
		{"id": 2, "name": "Half-Life: Alyx Mod"}
	]`)
	client := fakeClient(fake, ClientOptions{})

	results, err := client.Search(context.Background(), "Half-Life: Alyx / 100% ♥")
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
	if _, err := client.Search(context.Background(), "Half-Life: Alyx / 100% ♥"); err != nil {
		t.Fatalf("second Search: %v", err)
	}
	if n := fake.Count("/search/autocomplete/Half-Life%3A%20Alyx%20%2F%20100%25%20%E2%99%A5"); n != 1 {
		t.Fatalf("upstream requests = %d, want 1 (cached)", n)
	}
}

func TestClientNotFoundIsCachedAsNothing(t *testing.T) {
	fake := gamestest.NewSteamGridDB(t)
	client := fakeClient(fake, ClientOptions{})
	for range 2 {
		detail, err := client.Game(context.Background(), 42)
		if err != nil || detail != nil {
			t.Fatalf("Game = %v, %v; want nil, nil", detail, err)
		}
	}
	if n := fake.Count("/games/id/42"); n != 1 {
		t.Fatalf("upstream requests = %d, want 1", n)
	}
	// A success envelope without data also means "nothing there".
	fake.Handle("/heroes/game/42", func(w http.ResponseWriter, r *http.Request) {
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
	fake := gamestest.NewSteamGridDB(t)
	fake.Data("/icons/game/7", `[{"id": 9, "url": "https://cdn2.steamgriddb.com/icon/a.png", "width": 256, "style": "official"}]`)
	client := fakeClient(fake, ClientOptions{})
	ctx := context.Background()
	for _, fresh := range []bool{false, false, true} {
		assets, err := client.Assets(ctx, 7, RoleIcon, fresh)
		if err != nil || len(assets) != 1 || assets[0].URL != "https://cdn2.steamgriddb.com/icon/a.png" ||
			assets[0].Width == nil || *assets[0].Width != 256 || assets[0].Height != nil {
			t.Fatalf("Assets = %+v, %v", assets, err)
		}
	}
	if n := fake.Count("/icons/game/7"); n != 2 {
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
			fake := gamestest.NewSteamGridDB(t)
			fake.Handle("/search/autocomplete/x", tt.handler)
			client := fakeClient(fake, ClientOptions{})
			_, err := client.Search(context.Background(), "x")
			assertUpstream(t, err, tt.status, tt.unavailable, tt.message)
			// Errors are not cached: the next caller asks again.
			client.Search(context.Background(), "x") //nolint:errcheck
			if n := fake.Count("/search/autocomplete/x"); n != 2 {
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
	fake := gamestest.NewSteamGridDB(t)
	client := fakeClient(fake, ClientOptions{})
	fake.Close()
	_, err := client.Search(context.Background(), "x")
	assertUpstream(t, err, 0, true, "SteamGridDB request failed")
}

func TestClientTimeouts(t *testing.T) {
	for _, stage := range []string{"headers", "body"} {
		t.Run(stage, func(t *testing.T) {
			fake := gamestest.NewSteamGridDB(t)
			release := make(chan struct{})
			defer close(release)
			fake.Handle("/search/autocomplete/x", func(w http.ResponseWriter, r *http.Request) {
				if stage == "body" {
					fmt.Fprint(w, `{"success":true,"data":[`)
					w.(http.Flusher).Flush()
				}
				select {
				case <-release:
				case <-r.Context().Done():
				}
			})
			client := fakeClient(fake, ClientOptions{RequestTimeout: 50 * time.Millisecond})
			_, err := client.Search(t.Context(), "x")
			assertUpstream(t, err, 0, true, "timed out")
		})
	}
}

// Block the transport inside synctest so the queue and request deadlines
// use the same clock, without relying on network timing.
type blockedGames struct {
	release chan struct{}
	calls   atomic.Int32
}

func (b *blockedGames) RoundTrip(req *http.Request) (*http.Response, error) {
	b.calls.Add(1)
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-b.release:
	}
	body := fmt.Sprintf(`{"success":true,"data":{"id":%s,"name":"Celeste"}}`, path.Base(req.URL.Path))
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestClientQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		upstream := &blockedGames{release: make(chan struct{})}
		client := NewClient(ClientOptions{
			APIKey: "test-key", HTTPClient: &http.Client{Transport: upstream},
			MaxConcurrent: 2, MaxQueued: 1, QueueWaitTimeout: time.Second,
		})
		lookup := func(ctx context.Context, id int32) <-chan error {
			result := make(chan error, 1)
			go func() {
				game, err := client.Game(ctx, id)
				if err == nil && (game == nil || game.ID != id || game.Name != "Celeste") {
					err = fmt.Errorf("game %d: %+v", id, game)
				}
				result <- err
			}()
			synctest.Wait()
			return result
		}
		ctx, cancel := context.WithCancel(t.Context())
		first := lookup(ctx, 1)
		shared := lookup(t.Context(), 1)
		second := lookup(t.Context(), 2)
		queued := lookup(t.Context(), 3)
		if upstream.calls.Load() != 2 || client.waiting.Load() != 1 {
			t.Fatalf("requests = %d, queued = %d", upstream.calls.Load(), client.waiting.Load())
		}
		_, err := client.Game(t.Context(), 4)
		assertUpstream(t, err, 0, true, "SteamGridDB request queue is full")

		// Cancelling the first caller must leave the shared request running.
		cancel()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller: %v", err)
		}
		time.Sleep(time.Second)
		assertUpstream(t, <-queued, 0, true, "SteamGridDB request queue timed out")
		retry := lookup(t.Context(), 3)
		close(upstream.release)
		for _, result := range []<-chan error{shared, second, retry} {
			testutil.NoError(t, <-result)
		}
		if n := upstream.calls.Load(); n != 3 {
			t.Fatalf("requests = %d, want one per game", n)
		}
	})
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

func TestCatalogueWithoutKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("catalogue called without an API key: %s", r.URL)
	}))
	defer server.Close()
	client := NewClient(ClientOptions{BaseURL: server.URL})
	if results, err := client.Search(t.Context(), "example"); err != nil || len(results) != 0 {
		t.Fatalf("unconfigured search: %v, %v", results, err)
	}
	_, err := client.Game(t.Context(), 42)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || !upstream.Unavailable {
		t.Fatalf("unconfigured catalogue: %v", err)
	}
}
