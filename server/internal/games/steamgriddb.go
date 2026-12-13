package games

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zekurio/alloy/server/internal/httpx"
)

// DefaultSteamGridDBBaseURL is the API root every endpoint path is appended to.
const DefaultSteamGridDBBaseURL = "https://www.steamgriddb.com/api/v2"

const (
	heroDimensions = "1920x620,3840x1240"
	gridDimensions = "600x900,342x482,660x930"

	// The deadline covers the body too: a response that stalls after its
	// headers must not pin the caller (and every caller merged onto it).
	defaultRequestTimeout = 10 * time.Second
	// Asset listings for popular games run to a few hundred KB.
	maxResponseBytes = 4 << 20
	// SteamGridDB rate-limits per key. A library lookup fans out to one search
	// per unmatched name, so the whole process shares one small window.
	defaultMaxConcurrent = 4
	defaultMaxQueued     = 256
	// The request deadline starts only once a slot is free, so the wait for
	// one is bounded too: a caller at the back of a full queue gives up
	// instead of holding its HTTP request open for minutes.
	defaultQueueWait = 20 * time.Second

	// Successful answers, "nothing found" included, are reused for a while so
	// a name that never matches or an id that does not exist costs one
	// round-trip per window instead of one per read. Errors are never cached:
	// the next caller retries.
	searchCacheTTL        = 10 * time.Minute
	gameCacheTTL          = time.Hour
	assetCacheTTL         = time.Hour
	searchCacheMaxEntries = 1024
	gameCacheMaxEntries   = 1024
	assetCacheMaxEntries  = 2048
)

// Asset roles, the artwork slots of a game.
const (
	RoleHero = "hero"
	RoleGrid = "grid"
	RoleLogo = "logo"
	RoleIcon = "icon"
)

// AssetRoles lists every artwork role in their canonical order.
var AssetRoles = [...]string{RoleHero, RoleGrid, RoleLogo, RoleIcon}

// IsAssetRole reports whether role names an artwork slot.
func IsAssetRole(role string) bool {
	switch role {
	case RoleHero, RoleGrid, RoleLogo, RoleIcon:
		return true
	}
	return false
}

// One listing per artwork role. Heroes and grids are filtered to the frames
// Alloy renders so every selectable asset works as page header or box art;
// logos and icons keep their own aspect ratios.
func assetListing(role string) (path, dimensions string) {
	switch role {
	case RoleHero:
		return "heroes", heroDimensions
	case RoleGrid:
		return "grids", gridDimensions
	case RoleLogo:
		return "logos", ""
	default:
		return "icons", ""
	}
}

// UpstreamError is a failed SteamGridDB call. Status is the HTTP status of
// the response it came from, or 0 when there was no usable response
// (network failure, timeout, full or timed-out request queue).
type UpstreamError struct {
	Message string
	Status  int
	// Unavailable marks failures that mean "SteamGridDB cannot be used right
	// now" (503) rather than "SteamGridDB answered something unusable" (502).
	Unavailable bool
	cause       error
}

func (e *UpstreamError) Error() string { return e.Message }
func (e *UpstreamError) Unwrap() error { return e.cause }

// HTTPError is the API error a handler returns for this failure:
// 503 upstream_unavailable or 502 upstream_error.
func (e *UpstreamError) HTTPError() *httpx.Error {
	if e.Unavailable {
		return httpx.NewError(http.StatusServiceUnavailable, "upstream_unavailable", e.Message).WithCause(e)
	}
	return httpx.NewError(http.StatusBadGateway, "upstream_error", e.Message).WithCause(e)
}

// UpstreamHTTPError maps err to its API error when it is a SteamGridDB
// failure and returns it unchanged otherwise, so a handler can write
// `return games.UpstreamHTTPError(err)`.
func UpstreamHTTPError(err error) error {
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		return upstream.HTTPError()
	}
	return err
}

// newUpstreamError classifies a failure. No response, a 5xx, and a rejected
// API key (401/403) are outages from the caller's point of view; anything
// else SteamGridDB answered is an upstream error.
func newUpstreamError(status int, cause error, format string, args ...any) *UpstreamError {
	return &UpstreamError{
		Message:     fmt.Sprintf(format, args...),
		Status:      status,
		Unavailable: status == 0 || status >= 500 || status == 401 || status == 403,
		cause:       cause,
	}
}

// Wire shapes SteamGridDB returns. Only these fields are read.

// SearchResult is one autocomplete row. ReleaseDate is Unix seconds when
// SteamGridDB knows it.
type SearchResult struct {
	ID          int32
	Name        string
	ReleaseDate *int64
	Types       []string
	Verified    *bool
}

// GameDetail is SteamGridDB's record for one game id.
type GameDetail struct {
	ID          int32
	Name        string
	ReleaseDate *int64
}

// Asset is one artwork candidate as SteamGridDB lists it (the
// AdminSteamGridDBAsset schema).
type Asset struct {
	ID     int64   `json:"id"`
	URL    string  `json:"url"`
	Thumb  *string `json:"thumb,omitempty"`
	Width  *int64  `json:"width,omitempty"`
	Height *int64  `json:"height,omitempty"`
	Style  *string `json:"style,omitempty"`
	NSFW   *bool   `json:"nsfw,omitempty"`
	Humor  *bool   `json:"humor,omitempty"`
}

// ClientOptions configures a Client. Zero values take the production
// defaults.
type ClientOptions struct {
	APIKey string
	// BaseURL replaces DefaultSteamGridDBBaseURL (tests point it at an
	// httptest server).
	BaseURL          string
	HTTPClient       *http.Client
	MaxConcurrent    int
	MaxQueued        int
	RequestTimeout   time.Duration
	QueueWaitTimeout time.Duration
	// Now is the cache clock.
	Now func() time.Time
}

// Client calls the SteamGridDB API. All calls share one concurrency window
// and queue, and successful answers are cached per URL. It is safe for
// concurrent use; create one per process.
type Client struct {
	apiKey         string
	baseURL        string
	http           *http.Client
	slots          chan struct{}
	maxQueued      int64
	waiting        atomic.Int64
	requestTimeout time.Duration
	queueWait      time.Duration

	searches *endpointCache[[]SearchResult]
	details  *endpointCache[*GameDetail]
	assets   *endpointCache[[]Asset]
}

// NewClient builds a client.
func NewClient(opts ClientOptions) *Client {
	if opts.BaseURL == "" {
		opts.BaseURL = DefaultSteamGridDBBaseURL
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = defaultMaxConcurrent
	}
	if opts.MaxQueued <= 0 {
		opts.MaxQueued = defaultMaxQueued
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = defaultRequestTimeout
	}
	if opts.QueueWaitTimeout <= 0 {
		opts.QueueWaitTimeout = defaultQueueWait
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTPClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		// Never more than MaxConcurrent requests are in flight, so that many
		// idle connections cover every reuse.
		transport.MaxIdleConnsPerHost = opts.MaxConcurrent
		transport.MaxConnsPerHost = opts.MaxConcurrent
		transport.IdleConnTimeout = 90 * time.Second
		transport.ResponseHeaderTimeout = opts.RequestTimeout
		opts.HTTPClient = &http.Client{Transport: transport}
	}
	return &Client{
		apiKey:         opts.APIKey,
		baseURL:        strings.TrimRight(opts.BaseURL, "/"),
		http:           opts.HTTPClient,
		slots:          make(chan struct{}, opts.MaxConcurrent),
		maxQueued:      int64(opts.MaxQueued),
		requestTimeout: opts.RequestTimeout,
		queueWait:      opts.QueueWaitTimeout,
		searches:       newEndpointCache[[]SearchResult](searchCacheTTL, searchCacheMaxEntries, opts.Now),
		details:        newEndpointCache[*GameDetail](gameCacheTTL, gameCacheMaxEntries, opts.Now),
		assets:         newEndpointCache[[]Asset](assetCacheTTL, assetCacheMaxEntries, opts.Now),
	}
}

// Search returns SteamGridDB's autocomplete results for query, in upstream
// order. query must be trimmed and non-empty.
func (c *Client) Search(ctx context.Context, query string) ([]SearchResult, error) {
	if c.apiKey == "" {
		return []SearchResult{}, nil
	}
	endpoint := c.baseURL + "/search/autocomplete/" + encodeURIComponent(query)
	return c.searches.load(ctx, endpoint, false, func(ctx context.Context) ([]SearchResult, error) {
		var raw []searchResultJSON
		found, err := c.request(ctx, endpoint, &raw)
		if err != nil || !found {
			return nil, err
		}
		results := make([]SearchResult, 0, len(raw))
		for _, row := range raw {
			if row.ID == nil || row.Name == nil {
				return nil, newUpstreamError(http.StatusOK, nil, "Unexpected SteamGridDB response data: search result without id or name")
			}
			results = append(results, SearchResult{
				ID: *row.ID, Name: *row.Name, ReleaseDate: row.ReleaseDate, Types: row.Types, Verified: row.Verified,
			})
		}
		return results, nil
	})
}

// Game returns SteamGridDB's record for id, or nil when SteamGridDB does not
// know it.
func (c *Client) Game(ctx context.Context, id int32) (*GameDetail, error) {
	endpoint := c.baseURL + "/games/id/" + strconv.FormatInt(int64(id), 10)
	return c.details.load(ctx, endpoint, false, func(ctx context.Context) (*GameDetail, error) {
		var raw *searchResultJSON
		found, err := c.request(ctx, endpoint, &raw)
		if err != nil || !found {
			return nil, err
		}
		if raw == nil || raw.ID == nil || raw.Name == nil {
			return nil, newUpstreamError(http.StatusOK, nil, "Unexpected SteamGridDB response data: game without id or name")
		}
		return &GameDetail{ID: *raw.ID, Name: *raw.Name, ReleaseDate: raw.ReleaseDate}, nil
	})
}

// Assets returns every asset SteamGridDB lists for one role of a game, in
// upstream order. Lazy ingestion keeps the first; the admin artwork picker
// offers them all and asks for fresh ones so newly uploaded art shows up at
// once (a fresh load still joins one in flight and refreshes the cache).
// NSFW and humor assets are excluded explicitly so the result does not
// depend on upstream defaults.
func (c *Client) Assets(ctx context.Context, id int32, role string, fresh bool) ([]Asset, error) {
	path, dimensions := assetListing(role)
	query := url.Values{}
	if dimensions != "" {
		query.Set("dimensions", dimensions)
	}
	query.Set("nsfw", "false")
	query.Set("humor", "false")
	endpoint := c.baseURL + "/" + path + "/game/" + strconv.FormatInt(int64(id), 10) + "?" + query.Encode()
	return c.assets.load(ctx, endpoint, fresh, func(ctx context.Context) ([]Asset, error) {
		var raw []Asset
		found, err := c.request(ctx, endpoint, &raw)
		if err != nil || !found {
			return nil, err
		}
		for _, asset := range raw {
			if !isAbsoluteURL(asset.URL) || (asset.Thumb != nil && !isAbsoluteURL(*asset.Thumb)) {
				return nil, newUpstreamError(http.StatusOK, nil, "Unexpected SteamGridDB response data: asset without a valid url")
			}
		}
		if raw == nil {
			raw = []Asset{}
		}
		return raw, nil
	})
}

// assetFetch is the first asset of one role, telling "SteamGridDB lists
// none" (asset nil, err nil) apart from "the listing failed" (err set).
// Callers that persist artwork keep what they have on failure instead of
// clearing it.
type assetFetch struct {
	asset *Asset
	err   error
}

func (f assetFetch) url() *string {
	if f.asset == nil {
		return nil
	}
	u := f.asset.URL
	return &u
}

func (c *Client) firstAsset(ctx context.Context, id int32, role string) assetFetch {
	assets, err := c.Assets(ctx, id, role, false)
	if err != nil {
		return assetFetch{err: err}
	}
	if len(assets) == 0 {
		return assetFetch{}
	}
	return assetFetch{asset: &assets[0]}
}

type searchResultJSON struct {
	ID          *int32   `json:"id"`
	Name        *string  `json:"name"`
	ReleaseDate *int64   `json:"release_date"`
	Types       []string `json:"types"`
	Verified    *bool    `json:"verified"`
}

type envelope struct {
	Success *bool           `json:"success"`
	Errors  []string        `json:"errors"`
	Data    json.RawMessage `json:"data"`
}

// request performs one GET inside the shared window and decodes the
// envelope's data into dst. A 404 and a success envelope without data both
// mean "nothing there" and report found = false.
func (c *Client) request(ctx context.Context, endpoint string, dst any) (found bool, err error) {
	if c.apiKey == "" {
		return false, newUpstreamError(0, nil, "SteamGridDB is not configured")
	}
	release, err := c.acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, newUpstreamError(0, err, "SteamGridDB request failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")

	res, err := c.http.Do(req)
	if err != nil {
		if isTimeout(err) {
			return false, newUpstreamError(0, err, "SteamGridDB request timed out")
		}
		return false, newUpstreamError(0, err, "SteamGridDB request failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return false, newUpstreamError(res.StatusCode, nil, "SteamGridDB responded %s", res.Status)
	}

	var env envelope
	body := &limitedReader{r: res.Body, remaining: maxResponseBytes}
	if err := json.NewDecoder(body).Decode(&env); err != nil {
		switch {
		case errors.Is(err, errResponseTooLarge):
			return false, newUpstreamError(res.StatusCode, err, "SteamGridDB response exceeds the size limit")
		case isTimeout(err):
			// A stalled body is a timeout like a stalled connect: the 10 s
			// deadline is what the caller sees either way.
			return false, newUpstreamError(0, err, "SteamGridDB response timed out")
		case isReadError(err):
			return false, newUpstreamError(0, err, "SteamGridDB response failed: %v", err)
		}
		return false, newUpstreamError(res.StatusCode, err, "SteamGridDB returned invalid JSON: %v", err)
	}
	if env.Success == nil {
		return false, newUpstreamError(res.StatusCode, nil, "Unexpected SteamGridDB response shape: missing success")
	}
	if !*env.Success {
		message := "unknown error"
		if len(env.Errors) > 0 {
			message = strings.Join(env.Errors, ", ")
		}
		return false, newUpstreamError(res.StatusCode, nil, "SteamGridDB error: %s", message)
	}
	if env.Data == nil {
		return false, nil
	}
	if bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		return false, newUpstreamError(res.StatusCode, nil, "Unexpected SteamGridDB response data: null")
	}
	if err := json.Unmarshal(env.Data, dst); err != nil {
		return false, newUpstreamError(res.StatusCode, err, "Unexpected SteamGridDB response data: %v", err)
	}
	return true, nil
}

// acquire takes a slot in the shared window, queueing behind at most
// MaxQueued other callers for at most QueueWaitTimeout. Waiters are served
// in arrival order (blocked channel senders are queued FIFO).
func (c *Client) acquire(ctx context.Context) (release func(), err error) {
	release = func() { <-c.slots }
	select {
	case c.slots <- struct{}{}:
		return release, nil
	default:
	}
	if c.waiting.Add(1) > c.maxQueued {
		c.waiting.Add(-1)
		return nil, newUpstreamError(0, nil, "SteamGridDB request queue is full")
	}
	defer c.waiting.Add(-1)
	timer := time.NewTimer(c.queueWait)
	defer timer.Stop()
	select {
	case c.slots <- struct{}{}:
		return release, nil
	case <-timer.C:
		return nil, newUpstreamError(0, nil, "SteamGridDB request queue timed out")
	case <-ctx.Done():
		return nil, newUpstreamError(0, ctx.Err(), "SteamGridDB request queue timed out")
	}
}

var errResponseTooLarge = errors.New("response exceeds the size limit")

// limitedReader fails with errResponseTooLarge, instead of a silent EOF,
// once more than remaining bytes are read, so the decoder streams the body
// without buffering it whole and an oversized one is told apart from a
// truncated one.
type limitedReader struct {
	r         io.Reader
	remaining int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.remaining < 0 {
		return 0, errResponseTooLarge
	}
	if int64(len(p)) > l.remaining+1 {
		p = p[:l.remaining+1]
	}
	n, err := l.r.Read(p)
	l.remaining -= int64(n)
	if l.remaining < 0 {
		return n, errResponseTooLarge
	}
	return n, err
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// isReadError tells a transport failure mid-body from malformed JSON.
func isReadError(err error) bool {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		return false
	}
	return !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF)
}

func isAbsoluteURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme != "" && u.Host != ""
}

// encodeURIComponent escapes like JavaScript's function of that name, so a
// query is sent (and cached) the way SteamGridDB has always received it.
func encodeURIComponent(s string) string {
	const unreserved = "-_.!~*'()"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.IndexByte(unreserved, ch) >= 0 {
			b.WriteByte(ch)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", ch)
	}
	return b.String()
}

// endpointCache holds the answers of one endpoint, keyed by URL. Entries
// expire after the endpoint's TTL; the least recently used go first once the
// cache is full. Loads of a URL already loading share that load.
type endpointCache[V any] struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List // front = most recently used
	loads   flight[string, V]
}

type cacheEntry[V any] struct {
	key       string
	value     V
	expiresAt time.Time
}

func newEndpointCache[V any](ttl time.Duration, maxEntries int, now func() time.Time) *endpointCache[V] {
	return &endpointCache[V]{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        now,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
	}
}

// load returns the cached value while it is fresh, else a fetched one.
// fresh skips the cached value but still joins a load in flight and stores
// the result.
func (c *endpointCache[V]) load(ctx context.Context, key string, fresh bool, fetch func(context.Context) (V, error)) (V, error) {
	if !fresh {
		if value, ok := c.get(key); ok {
			return value, nil
		}
	}
	return c.loads.do(ctx, key, func(ctx context.Context) (V, error) {
		value, err := fetch(ctx)
		if err == nil {
			c.store(key, value)
		}
		return value, err
	})
}

func (c *endpointCache[V]) get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero V
	element, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	entry := element.Value.(*cacheEntry[V])
	if !c.now().Before(entry.expiresAt) {
		c.order.Remove(element)
		delete(c.entries, key)
		return zero, false
	}
	c.order.MoveToFront(element)
	return entry.value, true
}

func (c *endpointCache[V]) store(key string, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		c.order.Remove(element)
	}
	c.entries[key] = c.order.PushFront(&cacheEntry[V]{key: key, value: value, expiresAt: c.now().Add(c.ttl)})
	for c.order.Len() > c.maxEntries {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*cacheEntry[V]).key)
	}
}
