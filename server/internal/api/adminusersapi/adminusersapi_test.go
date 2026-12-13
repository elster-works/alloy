package adminusersapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/api/adminusersapi"
	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// settings is an identity.Settings whose passkey switch a test flips.
type settings struct {
	pool *pgxpool.Pool
	mu   sync.Mutex
	pk   bool
}

func (s *settings) PasskeyEnabled() bool          { s.mu.Lock(); defer s.mu.Unlock(); return s.pk }
func (s *settings) setPasskeys(on bool)           { s.mu.Lock(); defer s.mu.Unlock(); s.pk = on }
func (s *settings) OpenRegistrations() bool       { return false }
func (s *settings) RequireAuthToBrowse() bool     { return true }
func (s *settings) OIDCUsable() bool              { return false }
func (s *settings) OIDC() config.OIDC             { return config.OIDC{} }
func (s *settings) Appearance() config.Appearance { return config.Appearance{} }
func (s *settings) Limits() config.Limits         { return config.Limits{UploadTTLSec: 900} }
func (s *settings) SetupComplete() bool           { return true }
func (s *settings) CompleteSetup(ctx context.Context, create func(pgx.Tx) error) error {
	return db.Tx(ctx, s.pool, create)
}

// accounts stands in for the accounts package: deletion disables through
// identity, then deletes the row; deleting marks users whose deletion is
// "running".
type accounts struct {
	pool     *pgxpool.Pool
	identity *identity.Service

	mu       sync.Mutex
	deleting map[string]bool
	sources  []identity.DisableSource
	ctxErr   []bool
}

func (a *accounts) DeleteUserAccount(ctx context.Context, userID string, source identity.DisableSource) (bool, error) {
	a.mu.Lock()
	a.sources = append(a.sources, source)
	a.ctxErr = append(a.ctxErr, ctx.Done() != nil)
	a.mu.Unlock()
	_, found, err := a.identity.DisableUser(ctx, userID, source)
	if err != nil || !found {
		return found, err
	}
	tag, err := a.pool.Exec(ctx, `delete from "user" where id = $1`, userID)
	return tag.RowsAffected() == 1, err
}

func (a *accounts) WithInactive(userID string, operation func() error) (bool, error) {
	a.mu.Lock()
	busy := a.deleting[userID]
	a.mu.Unlock()
	if busy {
		return false, nil
	}
	return true, operation()
}

func (a *accounts) setDeleting(userID string, on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.deleting[userID] = on
}

type fixture struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	settings *settings
	identity *identity.Service
	accounts *accounts
	anon     *testutil.Client
	admin    *testutil.Client
	user     *testutil.Client
	adminID  string
	userID   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	f := &fixture{t: t, ctx: context.Background(), pool: pool, settings: &settings{pool: pool, pk: true}}
	sessions := testutil.Sessions(pool)
	f.identity = identity.New(identity.Options{
		Pool:            pool,
		Settings:        f.settings,
		Sessions:        sessions,
		PublicServerURL: "http://localhost:2552",
		Production:      true,
		SetupToken:      "0123456789abcdef0123456789abcdef",
	})
	f.accounts = &accounts{pool: pool, identity: f.identity, deleting: map[string]bool{}}
	api := adminusersapi.New(adminusersapi.Deps{
		Pool:     pool,
		Sessions: sessions,
		Identity: f.identity,
		Accounts: f.accounts,
	})
	router := httpx.NewRouter("/api/v1")
	api.Register(router)
	spectest.AssertRoutesInSpec(t, router.Routes())

	f.anon = testutil.Serve(t, httpx.PrivateByDefault(sessions.Attach(router)))
	admin := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "root", Role: "admin"})
	f.adminID = admin.ID
	f.passkey(admin.ID)
	f.admin = f.anon.As(testutil.SessionCookie(t, pool, admin.ID))
	user := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "plain"})
	f.userID = user.ID
	f.user = f.anon.As(testutil.SessionCookie(t, pool, user.ID))
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (f *fixture) scalar(dst any, sql string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, sql, args...).Scan(dst); err != nil {
		f.t.Fatalf("query %q: %v", sql, err)
	}
}

func (f *fixture) passkey(userID string) {
	f.t.Helper()
	f.exec(`insert into user_passkey (user_id, credential_id, public_key, device_type)
	        values ($1, $2, 'pk', 'multiDevice')`, userID, auth.RandomToken(16))
}

// adminWithPasskey creates another active admin who can sign in, and a
// client signed in as them.
func (f *fixture) adminWithPasskey(username string) (string, *testutil.Client) {
	f.t.Helper()
	u := testutil.CreateUser(f.t, f.pool, testutil.UserOptions{Username: username, Role: "admin"})
	f.passkey(u.ID)
	return u.ID, f.anon.As(testutil.SessionCookie(f.t, f.pool, u.ID))
}

func (f *fixture) clip(authorID, status string, size int64) {
	f.t.Helper()
	f.exec(`insert into clip (author_id, title, status, source_size_bytes) values ($1, 'clip', $2, $3)`,
		authorID, status, size)
}

type adminUser struct {
	ID                string  `json:"id"`
	Username          string  `json:"username"`
	Image             *string `json:"image"`
	Role              string  `json:"role"`
	Status            string  `json:"status"`
	DisabledAt        *string `json:"disabledAt"`
	AdminSuspendedAt  *string `json:"adminSuspendedAt"`
	CreatedAt         string  `json:"createdAt"`
	StorageQuotaBytes *int64  `json:"storageQuotaBytes"`
	StorageUsedBytes  int64   `json:"storageUsedBytes"`
	ClipCount         int64   `json:"clipCount"`
}

type userPage struct {
	Items      []adminUser `json:"items"`
	NextCursor *string     `json:"nextCursor"`
	Total      int         `json:"total"`
}

type passkeyLink struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

const unknownID = "00000000-0000-4000-8000-000000000000"

func TestAccess(t *testing.T) {
	f := newFixture(t)
	disabledAdmin := testutil.CreateUser(t, f.pool, testutil.UserOptions{Role: "admin", Status: "disabled"})
	disabled := f.anon.As(testutil.SessionCookie(t, f.pool, disabledAdmin.ID))
	ops := []struct {
		op, method, path string
		body             any
	}{
		{"listAdminUsers", "GET", "/api/v1/admin/users?limit=0", nil},
		{"updateAdminUser", "PATCH", "/api/v1/admin/users/" + f.userID, map[string]any{}},
		{"deleteAdminUser", "DELETE", "/api/v1/admin/users/" + f.userID, nil},
		{"createAdminInvite", "POST", "/api/v1/admin/invites", nil},
		{"createAdminUserPasskeyLink", "POST", "/api/v1/admin/users/" + f.userID + "/passkey-link", nil},
	}
	for _, op := range ops {
		t.Run(op.op, func(t *testing.T) {
			// Authentication comes before parameter validation.
			spectest.Check(t, f.anon.Do(op.method, op.path, op.body).Expect(t, 401), op.op)
			spectest.Check(t, f.user.Do(op.method, op.path, op.body).Expect(t, 403), op.op)
			spectest.Check(t, disabled.Do(op.method, op.path, op.body).Expect(t, 403), op.op)
		})
	}
	var exists bool
	f.scalar(&exists, `select exists (select 1 from "user" where id = $1)`, f.userID)
	if !exists {
		t.Fatal("a refused delete removed the user")
	}
}

func TestListAdminUsers(t *testing.T) {
	f := newFixture(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f.exec(`update "user" set created_at = $1 where id = $2`, base, f.adminID)
	f.exec(`update "user" set created_at = $1 where id = $2`, base.Add(time.Hour), f.userID)
	create := func(username string, created time.Time) string {
		u := testutil.CreateUser(t, f.pool, testutil.UserOptions{Username: username})
		f.exec(`update "user" set created_at = $1 where id = $2`, created, u.ID)
		return u.ID
	}
	alice := create("Alice", base.Add(2*time.Hour))
	// Three users share a sub-millisecond timestamp. The cursor must keep
	// its microseconds and use the ID to break the tie.
	tied := []string{
		create("malia", base.Add(3*time.Hour+123*time.Microsecond)),
		create("bob", base.Add(3*time.Hour+123*time.Microsecond)),
		create("a_lix", base.Add(3*time.Hour+123*time.Microsecond)),
	}
	f.exec(`update "user" set image = 'http://x/a.webp', storage_quota_bytes = 1000 where id = $1`, alice)
	f.exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, tied[1])
	f.clip(alice, "ready", 100)
	f.clip(alice, "processing", 20)
	f.clip(alice, "failed", 7) // neither counted nor stored

	var want []string
	rows, err := f.pool.Query(f.ctx, `select id::text from "user" order by created_at desc, id desc`)
	if err != nil {
		t.Fatal(err)
	}
	want, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(want) != 6 {
		t.Fatalf("users = %v, %v", want, err)
	}

	// Walk every page of two.
	var got []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		path := "/api/v1/admin/users?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		res := spectest.Check(t, f.admin.Get(path).Expect(t, 200), "listAdminUsers")
		var page userPage
		res.JSON(t, &page)
		if page.Total != 6 {
			t.Fatalf("total = %d", page.Total)
		}
		for _, u := range page.Items {
			got = append(got, u.ID)
			if u.ID == alice {
				if u.ClipCount != 2 || u.StorageUsedBytes != 120 || u.Image == nil ||
					u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 1000 || u.Status != "active" {
					t.Fatalf("alice = %+v", u)
				}
			}
			if u.ID == tied[1] && (u.Status != "disabled" || u.DisabledAt == nil || u.AdminSuspendedAt == nil) {
				t.Fatalf("bob = %+v", u)
			}
			if u.ID == f.adminID && (u.Role != "admin" || u.CreatedAt != "2026-01-01T00:00:00.000Z") {
				t.Fatalf("admin = %+v", u)
			}
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}

	// Default page size, everything on one page.
	var page userPage
	spectest.Check(t, f.admin.Get("/api/v1/admin/users").Expect(t, 200), "listAdminUsers").JSON(t, &page)
	if len(page.Items) != 6 || page.NextCursor != nil {
		t.Fatalf("default page = %d items, next %v", len(page.Items), page.NextCursor)
	}

	search := func(q string, limit int) userPage {
		t.Helper()
		var page userPage
		path := fmt.Sprintf("/api/v1/admin/users?limit=%d&search=%s", limit, q)
		spectest.Check(t, f.admin.Get(path).Expect(t, 200), "listAdminUsers").JSON(t, &page)
		return page
	}
	names := func(p userPage) string {
		var out []string
		for _, u := range p.Items {
			out = append(out, u.Username)
		}
		return strings.Join(out, ",")
	}
	// Case-insensitive substring; the tied rows come in id order.
	if p := search("LI", 50); p.Total != 3 || len(p.Items) != 3 || p.Items[len(p.Items)-1].Username != "Alice" {
		t.Fatalf("search LI = %d %s", p.Total, names(p))
	}
	// _ is a wildcard, not escaped: "a_i" matches Alice and malia, though
	// no name holds a literal "a_i".
	if p := search("a_i", 50); p.Total != 2 {
		t.Fatalf("search a_i = %d %s", p.Total, names(p))
	}
	// Trimmed; blank means no filter.
	if p := search("%20%20bob%20", 50); p.Total != 1 || names(p) != "bob" {
		t.Fatalf("search bob = %d %s", p.Total, names(p))
	}
	if p := search("%20%20", 50); p.Total != 6 {
		t.Fatalf("blank search = %d", p.Total)
	}
	if p := search("nobody", 50); p.Total != 0 || p.Items == nil || len(p.Items) != 0 || p.NextCursor != nil {
		t.Fatalf("empty search = %+v", p)
	}
	// total counts every match while the cursor walks them.
	first := search("li", 2)
	if first.Total != 3 || len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first search page = %+v", first)
	}
	var second userPage
	spectest.Check(t, f.admin.Get("/api/v1/admin/users?limit=2&search=li&cursor="+*first.NextCursor).Expect(t, 200),
		"listAdminUsers").JSON(t, &second)
	if second.Total != 3 || len(second.Items) != 1 || second.NextCursor != nil || second.Items[0].Username != "Alice" {
		t.Fatalf("second search page = %+v", second)
	}

	for _, bad := range []struct{ query, code string }{
		{"limit=0", "validation_failed"},
		{"limit=101", "validation_failed"},
		{"limit=abc", "validation_failed"},
		{"search=" + strings.Repeat("x", 101), "validation_failed"},
		{"cursor=***", "invalid_cursor"},
		{"cursor=e30", "invalid_cursor"}, // {}
		// {"createdAt":"2026-01-01T00:00:00.000Z","id":"nope"}
		{"cursor=eyJjcmVhdGVkQXQiOiIyMDI2LTAxLTAxVDAwOjAwOjAwLjAwMFoiLCJpZCI6Im5vcGUifQ", "invalid_cursor"},
	} {
		res := spectest.Check(t, f.admin.Get("/api/v1/admin/users?"+bad.query).Expect(t, 400), "listAdminUsers")
		if res.ErrorCode() != bad.code {
			t.Fatalf("%s: code %s, want %s", bad.query, res.ErrorCode(), bad.code)
		}
	}
	// 100 characters after trimming is fine.
	spectest.Check(t, f.admin.Get("/api/v1/admin/users?search=%20"+strings.Repeat("x", 100)+"%20").Expect(t, 200), "listAdminUsers")
}

func (f *fixture) patch(client *testutil.Client, id string, body any) *testutil.Response {
	f.t.Helper()
	return spectest.Check(f.t, client.Do("PATCH", "/api/v1/admin/users/"+id, body), "updateAdminUser")
}

func expectCode(t *testing.T, res *testutil.Response, status int, code string) {
	t.Helper()
	res.Expect(t, status)
	if res.ErrorCode() != code {
		t.Fatalf("code = %s, want %s (%s)", res.ErrorCode(), code, res.Body)
	}
}

func TestUpdateAdminUserFields(t *testing.T) {
	f := newFixture(t)
	f.clip(f.userID, "ready", 50)

	var u adminUser
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaBytes": 5000}).Expect(t, 200).JSON(t, &u)
	if u.ID != f.userID || u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 5000 ||
		u.StorageUsedBytes != 50 || u.ClipCount != 1 {
		t.Fatalf("quota update = %+v", u)
	}
	f.patch(f.admin, f.userID, json.RawMessage(`{"storageQuotaBytes":1e3}`)).Expect(t, 200).JSON(t, &u)
	if *u.StorageQuotaBytes != 1000 {
		t.Fatalf("1e3 = %d", *u.StorageQuotaBytes)
	}
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaBytes": int64(1<<53 - 1)}).Expect(t, 200).JSON(t, &u)
	if *u.StorageQuotaBytes != 1<<53-1 {
		t.Fatalf("max quota = %d", *u.StorageQuotaBytes)
	}
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaBytes": nil}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes != nil {
		t.Fatalf("unlimited quota = %v", *u.StorageQuotaBytes)
	}

	// Role changes, upper-case id normalised.
	f.patch(f.admin, strings.ToUpper(f.userID), map[string]any{"role": "admin"}).Expect(t, 200).JSON(t, &u)
	if u.Role != "admin" || u.ID != f.userID {
		t.Fatalf("promote = %+v", u)
	}

	for _, bad := range []string{
		`{}`,
		`null`,
		`{"storageQuotaBytes":0}`,
		`{"storageQuotaBytes":-5}`,
		`{"storageQuotaBytes":1.5}`,
		`{"storageQuotaBytes":9007199254740992}`,
		`{"storageQuotaBytes":"10"}`,
		`{"role":"owner"}`,
		`{"role":null}`,
		`{"status":"banned"}`,
		`{"status":null,"storageQuotaBytes":10}`,
		`{"role":`,
	} {
		res := f.patch(f.admin, f.userID, []byte(bad))
		expectCode(t, res, 400, "validation_failed")
	}
	var quota *int64
	f.scalar(&quota, `select storage_quota_bytes from "user" where id = $1`, f.userID)
	if quota != nil {
		t.Fatalf("a refused update changed the quota to %d", *quota)
	}
	res := f.patch(f.admin, f.userID, json.RawMessage(`{}`))
	if !strings.Contains(string(res.Body), "No updates provided") {
		t.Fatalf("empty patch body = %s", res.Body)
	}

	expectCode(t, f.patch(f.admin, unknownID, map[string]any{"role": "user"}), 404, "not_found")
	expectBadParam(t, f.patch(f.admin, "not-a-uuid", map[string]any{"role": "user"}), "userId")
	expectCode(t, f.patch(f.admin, unknownID, map[string]any{"status": "active"}), 404, "not_found")

	big := bytes.Repeat([]byte(" "), 1<<20+1)
	expectCode(t, f.patch(f.admin, f.userID, big), 413, "payload_too_large")
}

func TestUpdateAdminUserStatus(t *testing.T) {
	f := newFixture(t)
	// A second session of the user, so suspension ends both.
	testutil.SessionCookie(t, f.pool, f.userID)

	var u adminUser
	f.patch(f.admin, f.userID, map[string]any{"status": "disabled"}).Expect(t, 200).JSON(t, &u)
	if u.Status != "disabled" || u.DisabledAt == nil || u.AdminSuspendedAt == nil || *u.DisabledAt != *u.AdminSuspendedAt {
		t.Fatalf("suspend = %+v", u)
	}
	var sessions int
	f.scalar(&sessions, `select count(*) from auth_session where user_id = $1`, f.userID)
	if sessions != 0 {
		t.Fatalf("%d sessions survived the suspension", sessions)
	}
	f.user.Get("/api/v1/admin/users").Expect(t, 401)

	// A second suspension keeps the first adminSuspendedAt.
	firstSuspension := *u.AdminSuspendedAt
	time.Sleep(5 * time.Millisecond)
	f.patch(f.admin, f.userID, map[string]any{"status": "disabled"}).Expect(t, 200).JSON(t, &u)
	if *u.AdminSuspendedAt != firstSuspension {
		t.Fatalf("adminSuspendedAt moved from %s to %s", firstSuspension, *u.AdminSuspendedAt)
	}

	// Reactivating is refused while the account's deletion runs.
	f.accounts.setDeleting(f.userID, true)
	expectCode(t, f.patch(f.admin, f.userID, map[string]any{"status": "active"}), 409, "account_deletion_in_progress")
	var status string
	f.scalar(&status, `select status from "user" where id = $1`, f.userID)
	if status != "disabled" {
		t.Fatalf("status = %s after a refused reactivation", status)
	}
	// Other changes are not guarded.
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaBytes": 10}).Expect(t, 200)
	f.accounts.setDeleting(f.userID, false)

	f.patch(f.admin, f.userID, map[string]any{"status": "active"}).Expect(t, 200).JSON(t, &u)
	if u.Status != "active" || u.DisabledAt != nil || u.AdminSuspendedAt != nil {
		t.Fatalf("reactivate = %+v", u)
	}
}

func TestUpdateAdminUserLastAdmin(t *testing.T) {
	f := newFixture(t)
	for _, body := range []map[string]any{
		{"role": "user"},
		{"status": "disabled"},
		{"role": "user", "status": "disabled", "storageQuotaBytes": 10},
	} {
		expectCode(t, f.patch(f.admin, f.adminID, body), 400, "last_admin_sign_in")
	}

	// Another active admin without a sign-in method does not count.
	other := testutil.CreateUser(t, f.pool, testutil.UserOptions{Username: "other", Role: "admin"})
	expectCode(t, f.patch(f.admin, f.adminID, map[string]any{"role": "user"}), 400, "last_admin_sign_in")
	// Nor does one whose passkey is unusable while passkeys are off.
	f.passkey(other.ID)
	f.settings.setPasskeys(false)
	expectCode(t, f.patch(f.admin, f.adminID, map[string]any{"status": "disabled"}), 400, "last_admin_sign_in")
	f.settings.setPasskeys(true)

	var role, status string
	f.scalar(&role, `select role || ' ' || status from "user" where id = $1`, f.adminID)
	if role != "admin active" {
		t.Fatalf("admin is %s after refused changes", role)
	}

	// Quota changes on the last admin are fine.
	f.patch(f.admin, f.adminID, map[string]any{"storageQuotaBytes": 10}).Expect(t, 200)

	// With another admin who can sign in, demoting yourself works, and the
	// next admin request is refused.
	var u adminUser
	f.patch(f.admin, f.adminID, map[string]any{"role": "user"}).Expect(t, 200).JSON(t, &u)
	if u.Role != "user" {
		t.Fatalf("self-demotion = %+v", u)
	}
	spectest.Check(t, f.admin.Get("/api/v1/admin/users").Expect(t, 403), "listAdminUsers")

	// Now "other" is the last admin and cannot be suspended.
	otherClient := f.anon.As(testutil.SessionCookie(t, f.pool, other.ID))
	expectCode(t, f.patch(otherClient, other.ID, map[string]any{"status": "disabled"}), 400, "last_admin_sign_in")
	f.scalar(&status, `select status from "user" where id = $1`, other.ID)
	if status != "active" {
		t.Fatalf("last admin status = %s", status)
	}
}

func TestUpdateAdminUserConcurrentDemotions(t *testing.T) {
	f := newFixture(t)
	bID, b := f.adminWithPasskey("second")
	for round := 0; round < 10; round++ {
		f.exec(`update "user" set role = 'admin' where id = any($1::uuid[])`, []string{f.adminID, bID})
		var wg sync.WaitGroup
		results := make([]*testutil.Response, 2)
		start := make(chan struct{})
		for i, c := range []struct {
			client *testutil.Client
			target string
		}{{f.admin, bID}, {b, f.adminID}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results[i] = c.client.Do("PATCH", "/api/v1/admin/users/"+c.target, map[string]any{"role": "user"})
			}()
		}
		close(start)
		wg.Wait()

		ok := 0
		for _, res := range results {
			spectest.Check(t, res, "updateAdminUser")
			switch {
			case res.StatusCode == 200:
				ok++
			case res.StatusCode == 400 && res.ErrorCode() == "last_admin_sign_in":
			case res.StatusCode == 403: // demoted before its own request was admitted
			default:
				t.Fatalf("round %d: unexpected %d %s", round, res.StatusCode, res.Body)
			}
		}
		var admins int
		f.scalar(&admins, `select count(*) from "user" where role = 'admin' and status = 'active'`)
		if ok != 1 || admins != 1 {
			t.Fatalf("round %d: %d demotions succeeded, %d admins left", round, ok, admins)
		}
	}
}

func TestDeleteAdminUser(t *testing.T) {
	f := newFixture(t)
	del := func(id string) *testutil.Response {
		return spectest.Check(t, f.admin.Do("DELETE", "/api/v1/admin/users/"+id, nil), "deleteAdminUser")
	}
	res := del(strings.ToUpper(f.userID)).Expect(t, 204)
	if len(res.Body) != 0 {
		t.Fatalf("204 body = %q", res.Body)
	}
	var exists bool
	f.scalar(&exists, `select exists (select 1 from "user" where id = $1)`, f.userID)
	if exists {
		t.Fatal("user still exists")
	}
	if len(f.accounts.sources) != 1 || f.accounts.sources[0] != identity.DisabledByAdministrator {
		t.Fatalf("sources = %v", f.accounts.sources)
	}
	if f.accounts.ctxErr[0] {
		t.Fatal("the deletion's context can be cancelled by the request")
	}

	// Not idempotent.
	expectCode(t, del(f.userID), 404, "not_found")
	expectCode(t, del(unknownID), 404, "not_found")
	expectBadParam(t, del("nope"), "userId")

	// The last admin who can sign in cannot be deleted, not even by
	// themselves.
	expectCode(t, del(f.adminID), 400, "last_admin_sign_in")
	var status string
	f.scalar(&status, `select status from "user" where id = $1`, f.adminID)
	if status != "active" {
		t.Fatalf("admin status = %s after refused delete", status)
	}
	otherID, _ := f.adminWithPasskey("heir")
	del(f.adminID).Expect(t, 204)
	f.scalar(&exists, `select exists (select 1 from "user" where id = $1)`, otherID)
	if !exists {
		t.Fatal("the other admin is gone")
	}
}

func linkToken(t *testing.T, link passkeyLink) string {
	t.Helper()
	const prefix = "http://localhost:2552/enroll#"
	if !strings.HasPrefix(link.URL, prefix) || len(link.URL) == len(prefix) {
		t.Fatalf("url = %s", link.URL)
	}
	return strings.TrimPrefix(link.URL, prefix)
}

func expiresIn(t *testing.T, link passkeyLink, want time.Duration) {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, link.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(at) - want; d > time.Minute || d < -time.Minute {
		t.Fatalf("expires at %s, want about now + %s", link.ExpiresAt, want)
	}
}

func (f *fixture) live(token string) *identity.PasskeyLink {
	f.t.Helper()
	link, err := f.identity.FindPasskeyLink(f.ctx, token)
	if err != nil {
		f.t.Fatal(err)
	}
	return link
}

func TestCreateAdminInvite(t *testing.T) {
	f := newFixture(t)
	invite := func() passkeyLink {
		var link passkeyLink
		spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/invites", nil).Expect(t, 201), "createAdminInvite").JSON(t, &link)
		return link
	}
	first, second := invite(), invite()
	expiresIn(t, first, 7*24*time.Hour)
	a, b := linkToken(t, first), linkToken(t, second)
	if a == b {
		t.Fatal("two invites share a token")
	}
	// A new invite does not revoke earlier ones; both are invites.
	for _, token := range []string{a, b} {
		if link := f.live(token); link == nil || link.User != nil {
			t.Fatalf("invite %s = %+v", token, link)
		}
	}
	// Only the hash is stored.
	var stored int
	f.scalar(&stored, `select count(*) from auth_challenge where identifier = any($1) or challenge = any($1)`, []string{a, b})
	if stored != 0 {
		t.Fatal("a raw invite token is stored")
	}
	f.scalar(&stored, `select count(*) from auth_challenge where purpose = 'passkey-link' and identifier = $1 and user_id is null`, auth.HashToken(a))
	if stored != 1 {
		t.Fatalf("hashed invite rows = %d", stored)
	}

	f.settings.setPasskeys(false)
	expectCode(t, spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/invites", nil), "createAdminInvite"), 400, "passkeys_disabled")
}

func TestCreateAdminUserPasskeyLink(t *testing.T) {
	f := newFixture(t)
	create := func(id string) *testutil.Response {
		return spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/users/"+id+"/passkey-link", nil), "createAdminUserPasskeyLink")
	}
	var first, second passkeyLink
	create(f.userID).Expect(t, 200).JSON(t, &first)
	expiresIn(t, first, time.Hour)
	if link := f.live(linkToken(t, first)); link == nil || link.User == nil || link.User.ID != f.userID {
		t.Fatalf("link = %+v", link)
	}
	// A new link replaces the earlier one.
	create(strings.ToUpper(f.userID)).Expect(t, 200).JSON(t, &second)
	if f.live(linkToken(t, first)) != nil {
		t.Fatal("the replaced link still works")
	}
	if link := f.live(linkToken(t, second)); link == nil || link.User.ID != f.userID {
		t.Fatalf("second link = %+v", link)
	}

	// Status is not checked.
	f.exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, f.userID)
	create(f.userID).Expect(t, 200)

	expectCode(t, create(unknownID), 404, "not_found")
	expectBadParam(t, create("not-a-uuid"), "userId")

	// passkeys_disabled comes before the lookup.
	f.settings.setPasskeys(false)
	expectCode(t, create(f.userID), 400, "passkeys_disabled")
	expectCode(t, create(unknownID), 400, "passkeys_disabled")
	// A malformed id is refused first.
	expectBadParam(t, create("not-a-uuid"), "userId")
}

// expectBadParam checks a 400 validation_failed whose issues name the path
// parameter param.
func expectBadParam(t *testing.T, res *testutil.Response, param string) {
	t.Helper()
	res.Expect(t, 400)
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Issues []httpx.Issue `json:"issues"`
			} `json:"details"`
		} `json:"error"`
	}
	res.JSON(t, &body)
	if body.Error.Code == "validation_failed" {
		for _, issue := range body.Error.Details.Issues {
			if issue.Path == param {
				return
			}
		}
	}
	t.Fatalf("%s %s: want validation_failed naming %q, got %s", res.Request.Method, res.Request.URL.Path, param, res.Body)
}
