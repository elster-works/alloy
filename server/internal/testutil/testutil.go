// Package testutil gives tests a real Postgres database and a few fixtures.
//
// Tests need DATABASE_URL (or FUNKBILD_TEST_DATABASE_URL) pointing at a server
// where the role may create databases; the Nix dev shell provides one. Each
// call to DB clones a migrated template database, so tests are isolated and
// may run in parallel. Without a database URL the test is skipped.
package testutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/env"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/migrations"
)

// Eventually polls until check succeeds, reporting the last observation on
// timeout. Space out repeated database and HTTP requests during longer waits.
func Eventually(t testing.TB, timeout time.Duration, what string, check func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for delay := 10 * time.Millisecond; ; delay = min(delay*2, 100*time.Millisecond) {
		done, state := check()
		if done {
			return
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("timed out after %s waiting for %s: %s", timeout, what, state)
		}
		time.Sleep(min(left, delay))
	}
}

// FilesUnder lists stored files, including links. A missing directory is empty.
func FilesUnder(t testing.TB, root, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	NoError(t, err)
	return files
}

// RequireTool resolves a test binary from PATH, skipping tests when it is unavailable.
func RequireTool(t testing.TB, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not on PATH (run the tests inside nix develop)", name)
	}
	return p
}

// FFmpegTools requires both the encoder and the probe.
func FFmpegTools(t testing.TB) (ffmpeg, ffprobe string) {
	t.Helper()
	return RequireTool(t, "ffmpeg"), RequireTool(t, "ffprobe")
}

// Concurrent starts n calls together and collects results in index order.
// Wait for every goroutine to arrive so setup cannot serialize the calls.
func Concurrent[T any](n int, call func(int) T) []T {
	results := make([]T, n)
	var ready, done sync.WaitGroup
	ready.Add(n)
	for i := range n {
		done.Go(func() {
			ready.Done()
			ready.Wait()
			results[i] = call(i)
		})
	}
	done.Wait()
	return results
}

// NoError fails at the call site for an unexpected error.
func NoError(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// CountingQuerier counts the statements sent through it.
type CountingQuerier struct {
	db.Querier
	Count atomic.Int64
}

func (c *CountingQuerier) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	c.Count.Add(1)
	return c.Querier.Exec(ctx, sql, args...)
}

func (c *CountingQuerier) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.Count.Add(1)
	return c.Querier.Query(ctx, sql, args...)
}

func (c *CountingQuerier) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.Count.Add(1)
	return c.Querier.QueryRow(ctx, sql, args...)
}

// Exec runs a fixture statement and reports the SQL on failure.
func Exec(t testing.TB, q db.Querier, sql string, args ...any) {
	t.Helper()
	if _, err := q.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// Value reads the single value of a test query.
func Value[T any](t testing.TB, q db.Querier, sql string, args ...any) T {
	t.Helper()
	var value T
	if err := q.QueryRow(context.Background(), sql, args...).Scan(&value); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return value
}

func baseURL(t testing.TB) string {
	t.Helper()
	for _, name := range []string{"FUNKBILD_TEST_DATABASE_URL", "DATABASE_URL"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	t.Skip("no DATABASE_URL: run tests inside `nix develop`")
	return ""
}

func withDatabase(t testing.TB, base, name string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse database url: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

// templateName derives the template database's name from the migration
// files, so a schema change gets a fresh template automatically.
func templateName(t testing.TB) string {
	t.Helper()
	hash := sha256.New()
	var names []string
	err := fs.WalkDir(migrations.FS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, path)
		}
		return err
	})
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	sort.Strings(names)
	for _, name := range names {
		content, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		hash.Write([]byte(name))
		hash.Write(content)
	}
	return "funkbild_test_tpl_utf8_" + hex.EncodeToString(hash.Sum(nil))[:12]
}

func randomName(prefix string) string {
	var raw [6]byte
	rand.Read(raw[:]) //nolint:errcheck
	return prefix + hex.EncodeToString(raw[:])
}

// retryTransient retries fn while the server is momentarily out of
// connection slots or the template is busy. Many test binaries share one
// server, so both happen under parallel runs.
func retryTransient(ctx context.Context, fn func() error) error {
	delay := 50 * time.Millisecond
	for {
		err := fn()
		if err == nil {
			return nil
		}
		switch db.ErrorCode(err) {
		case "53300", "55006", "57P03": // too_many_connections, object_in_use, cannot_connect_now
		default:
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		if delay < time.Second {
			delay *= 2
		}
	}
}

// createEmptyDatabase creates name as UTF-8, the encoding deployments use,
// whatever the cluster's default is. template0 is the only template that may
// be cloned into another encoding.
func createEmptyDatabase(ctx context.Context, admin *pgx.Conn, name string) error {
	_, err := admin.Exec(ctx, `create database `+pgx.Identifier{name}.Sanitize()+` template template0 encoding 'UTF8'`)
	return err
}

func migratedTemplate(t testing.TB, ctx context.Context, admin *pgx.Conn, base string) string {
	t.Helper()
	template := templateName(t)
	// One process at a time builds the template; everyone else waits and
	// then finds it.
	if _, err := admin.Exec(ctx, `select pg_advisory_lock(hashtext('funkbild_test_template'))`); err != nil {
		t.Fatalf("lock template: %v", err)
	}
	var exists bool
	if err := admin.QueryRow(ctx,
		`select exists (select 1 from pg_database where datname = $1)`, template,
	).Scan(&exists); err != nil {
		t.Fatalf("look up template: %v", err)
	}
	if !exists {
		building := template + "_building"
		admin.Exec(ctx, `drop database if exists `+pgx.Identifier{building}.Sanitize()) //nolint:errcheck
		if err := createEmptyDatabase(ctx, admin, building); err != nil {
			t.Fatalf("create template: %v", err)
		}
		conn, err := pgx.Connect(ctx, withDatabase(t, base, building))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Migrate(ctx, conn, migrations.FS)
		conn.Close(ctx)
		if err != nil {
			t.Fatalf("migrate template: %v", err)
		}
		if _, err := admin.Exec(ctx, `alter database `+pgx.Identifier{building}.Sanitize()+
			` rename to `+pgx.Identifier{template}.Sanitize()); err != nil {
			t.Fatalf("publish template: %v", err)
		}
	}
	if _, err := admin.Exec(ctx, `select pg_advisory_unlock(hashtext('funkbild_test_template'))`); err != nil {
		t.Fatalf("unlock template: %v", err)
	}
	return template
}

// DatabaseURL creates an isolated, migrated database and returns its URL.
// The database is dropped when the test ends.
func DatabaseURL(t testing.TB) string {
	t.Helper()
	return databaseURL(t, true)
}

// EmptyDatabaseURL creates a disposable database without Funkbild tables for migration tests.
func EmptyDatabaseURL(t testing.TB) string {
	t.Helper()
	return databaseURL(t, false)
}

func databaseURL(t testing.TB, migrated bool) string {
	t.Helper()
	base := baseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	var admin *pgx.Conn
	if err := retryTransient(ctx, func() (err error) {
		admin, err = pgx.Connect(ctx, base)
		return err
	}); err != nil {
		t.Fatalf("connect to test database server: %v", err)
	}
	defer admin.Close(context.Background())

	name := randomName("funkbild_test_")
	create := func() error { return createEmptyDatabase(ctx, admin, name) }
	if migrated {
		template := migratedTemplate(t, ctx, admin, base)
		create = func() error {
			_, err := admin.Exec(ctx, `create database `+pgx.Identifier{name}.Sanitize()+
				` template `+pgx.Identifier{template}.Sanitize())
			return err
		}
	}
	if err := retryTransient(ctx, create); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			return
		}
		defer conn.Close(context.Background())
		conn.Exec(ctx, `drop database if exists `+pgx.Identifier{name}.Sanitize()+` with (force)`) //nolint:errcheck
	})
	return withDatabase(t, base, name)
}

// DB creates an isolated, migrated database and returns a pool on it.
func DB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return DBWithLimit(t, 8)
}

// DBWithLimit sets the pool size for tests that need more concurrent connections.
func DBWithLimit(t testing.TB, maxConns int) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), DatabaseURL(t), maxConns)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Env returns a development environment for tests, with storage under a
// temporary directory. overrides replace or add variables.
func Env(t testing.TB, databaseURL string, overrides map[string]string) *env.Env {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{
		"DATABASE_URL": databaseURL, "FUNKBILD_ENV": "development",
		"PUBLIC_SERVER_URL":                   "http://localhost:2552",
		"FUNKBILD_STEAMGRIDDB_API_KEY":        "test-key",
		"FUNKBILD_STORAGE_FS_CLIPS_PATH":      dir + "/clips",
		"FUNKBILD_STORAGE_FS_THUMBNAILS_PATH": dir + "/thumbnails",
		"FUNKBILD_STORAGE_FS_ASSETS_PATH":     dir + "/assets",
	}
	maps.Copy(vars, overrides)
	parsed, err := env.Parse(func(name string) (string, bool) {
		value, ok := vars[name]
		return value, ok
	})
	if err != nil {
		t.Fatalf("parse test env: %v", err)
	}
	return parsed
}

// Sessions builds a session store on pool that trusts no proxies.
func Sessions(pool *pgxpool.Pool) *auth.Sessions {
	return auth.NewSessions(pool, httpx.NewClientIPResolver(nil, logx.Discard()), false)
}

// UserOptions customizes CreateUser. Zero values mean an active member
// account with a random username. Role ("admin" or "user") maps to the
// built-in admin or member group unless Groups is set.
type UserOptions struct {
	Username    string
	DisplayName string
	Role        string
	Groups      []string
	Status      string
}

// CreateUser inserts a user row, assigns its permission groups, and returns it.
func CreateUser(t testing.TB, pool *pgxpool.Pool, opts UserOptions) auth.User {
	t.Helper()
	if opts.Username == "" {
		opts.Username = randomName("user_")
	}
	if opts.Status == "" {
		opts.Status = "active"
	}
	var displayName *string
	if opts.DisplayName != "" {
		displayName = &opts.DisplayName
	}
	var disabledAt *time.Time
	if opts.Status == "disabled" {
		now := time.Now()
		disabledAt = &now
	}
	var user auth.User
	err := pool.QueryRow(context.Background(),
		`insert into "user" as u (username, display_name, status, disabled_at)
		 values ($1, $2, $3, $4)
		 returning `+auth.UserColumns,
		opts.Username, displayName, opts.Status, disabledAt,
	).Scan(auth.UserScanTargets(&user)...)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	slugs := opts.Groups
	if slugs == nil {
		switch opts.Role {
		case "admin":
			slugs = []string{"admin"}
		case "", "user":
			slugs = []string{"member"}
		default:
			slugs = []string{opts.Role}
		}
	}
	if len(slugs) > 0 {
		_, err = pool.Exec(context.Background(),
			`insert into user_group (user_id, group_id)
			 select $1, id from permission_group where slug = any($2::text[])
			 on conflict do nothing`,
			user.ID, slugs,
		)
		if err != nil {
			t.Fatalf("assign user groups: %v", err)
		}
	}
	var permCSV string
	err = pool.QueryRow(context.Background(),
		`select coalesce((
			select string_agg(distinct p, ',')
			from user_group ug
			join permission_group g on g.id = ug.group_id
			cross join lateral unnest(g.permissions) as p
			where ug.user_id = $1
		), '')`,
		user.ID,
	).Scan(&permCSV)
	if err != nil {
		t.Fatalf("load user perms: %v", err)
	}
	user.Perms = auth.ParsePermCSV(permCSV)
	return user
}

// SessionCookie inserts a live session for userID (the account may be
// disabled) and returns the cookie that authenticates as it.
func SessionCookie(t testing.TB, pool *pgxpool.Pool, userID string) *http.Cookie {
	t.Helper()
	token := auth.RandomToken(32)
	_, err := pool.Exec(context.Background(),
		`insert into auth_session (token_hash, user_id, expires_at, last_seen_at)
		 values ($1, $2, now() + interval '90 days', now())`,
		auth.HashToken(token), userID,
	)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return &http.Cookie{Name: auth.SessionCookie, Value: token, Path: "/"}
}

// Client is an HTTP client for a test server. It keeps cookies between
// requests like a browser, and sends same-origin fetch metadata so
// state-changing requests pass the CSRF check.
type Client struct {
	T       testing.TB
	BaseURL string
	HTTP    *http.Client
	// Header is added to every request.
	Header http.Header
}

// Serve starts handler on a test server and returns a client for it.
func Serve(t testing.TB, handler http.Handler) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	return &Client{
		T:       t,
		BaseURL: server.URL,
		HTTP: &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Header: http.Header{"Sec-Fetch-Site": []string{"same-origin"}},
	}
}

// NewBrowser opens an independent cookie jar, optionally seeded with cookies.
func (c *Client) NewBrowser(cookies ...*http.Cookie) *Client {
	jar, _ := cookiejar.New(nil)
	base, _ := url.Parse(c.BaseURL)
	jar.SetCookies(base, cookies)
	clone := *c
	httpClient := *c.HTTP
	httpClient.Jar = jar
	clone.HTTP = &httpClient
	clone.Header = c.Header.Clone()
	return &clone
}

// Response is a completed response with its body read.
type Response struct {
	*http.Response
	Body []byte
}

// JSON decodes the body into dst and fails the test on error.
func (r *Response) JSON(t testing.TB, dst any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, dst); err != nil {
		t.Fatalf("decode %s %s response: %v\nbody: %s", r.Request.Method, r.Request.URL.Path, err, r.Body)
	}
}

// ReadJSON decodes a typed response body.
func ReadJSON[T any](t testing.TB, r *Response) T {
	t.Helper()
	var body T
	r.JSON(t, &body)
	return body
}

// ReadItems decodes a list response, with or without a cursor.
func ReadItems[T any](t testing.TB, r *Response) []T {
	t.Helper()
	return ReadJSON[struct{ Items []T }](t, r).Items
}

// ItemIDs reads the ordered IDs from a list response.
func ItemIDs(t testing.TB, r *Response) []string {
	t.Helper()
	items := ReadItems[struct{ ID string }](t, r)
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

// Cookie returns the last Set-Cookie with this name, or nil.
func (r *Response) Cookie(name string) *http.Cookie {
	var found *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == name {
			found = c
		}
	}
	return found
}

// ErrorCode returns error.code of an API error body, or "".
func (r *Response) ErrorCode() string {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(r.Body, &body) //nolint:errcheck
	return body.Error.Code
}

// ErrorMessage returns the API error message.
func (r *Response) ErrorMessage(t testing.TB) string {
	t.Helper()
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	r.JSON(t, &body)
	return body.Error.Message
}

// IssuePaths returns the ordered paths of a validation_failed response.
func (r *Response) IssuePaths(t testing.TB) []string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Issues []httpx.Issue `json:"issues"`
			} `json:"details"`
		} `json:"error"`
	}
	r.JSON(t, &body)
	if body.Error.Code != "validation_failed" {
		t.Fatalf("code %q, want validation_failed: %s", body.Error.Code, r.Body)
	}
	paths := make([]string, len(body.Error.Details.Issues))
	for i, issue := range body.Error.Details.Issues {
		paths[i] = issue.Path
	}
	return paths
}

// Do sends a request. body may be nil, an io.Reader (sent as is), or any
// value (sent as JSON). headers are "Name", "value" pairs.
func (c *Client) Do(method, path string, body any, headers ...string) *Response {
	c.T.Helper()
	res, err := c.Request(method, path, body, headers...)
	if err != nil {
		c.T.Fatalf("%s %s: %v", method, path, err)
	}
	return res
}

// Request is Do without test assertions, for use from other goroutines.
func (c *Client) Request(method, path string, body any, headers ...string) (*Response, error) {
	var reader io.Reader
	contentType := ""
	switch value := body.(type) {
	case nil:
	case io.Reader:
		reader = value
	case []byte:
		reader = bytes.NewReader(value)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		reader = bytes.NewReader(encoded)
		contentType = "application/json"
	}
	req, err := http.NewRequest(method, c.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	for name, values := range c.Header {
		req.Header[name] = values
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if len(headers)%2 != 0 {
		return nil, fmt.Errorf("headers must be name/value pairs")
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	return &Response{Response: res, Body: data}, nil
}

// ConcurrentRequests reports transport errors on the test goroutine.
func ConcurrentRequests(t testing.TB, n int, request func(int) (*Response, error)) []*Response {
	t.Helper()
	errs := make([]error, n)
	results := Concurrent(n, func(i int) *Response {
		res, err := request(i)
		errs[i] = err
		return res
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	return results
}

// Get sends a GET.
func (c *Client) Get(path string, headers ...string) *Response {
	c.T.Helper()
	return c.Do(http.MethodGet, path, nil, headers...)
}

// Expect fails the test unless the response has the wanted status.
func (r *Response) Expect(t testing.TB, status int) *Response {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d\nbody: %s",
			r.Request.Method, r.Request.URL.Path, r.StatusCode, status, strings.TrimSpace(string(r.Body)))
	}
	return r
}

// ExpectError checks both the HTTP status and API error code.
func (r *Response) ExpectError(t testing.TB, status int, code string) *Response {
	t.Helper()
	r.Expect(t, status)
	if got := r.ErrorCode(); got != code {
		t.Fatalf("%s %s: error code %q, want %q (%s)", r.Request.Method, r.Request.URL.Path, got, code, r.Body)
	}
	return r
}

// ExpectIssue checks that a 400 response names the given validation path.
func (r *Response) ExpectIssue(t testing.TB, path string) {
	t.Helper()
	r.Expect(t, http.StatusBadRequest)
	if !slices.Contains(r.IssuePaths(t), path) {
		t.Fatalf("%s %s: want validation_failed naming %q, got %s", r.Request.Method, r.Request.URL.Path, path, r.Body)
	}
}
