package adminusersapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/accounts"
	"github.com/elster-works/funkbild/server/internal/api/adminusersapi"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clipops/clipopstest"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type fixture struct {
	testutil.Site
	ctx      context.Context
	media    clipopstest.Media
	settings *identitytest.Settings
	identity *identity.Service
	admin    *testutil.Client
	user     *testutil.Client
	adminID  string
	userID   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	f := &fixture{ctx: context.Background(), settings: identitytest.NewSettings(pool)}
	sessions := testutil.Sessions(pool)
	f.identity = identity.New(identity.Options{
		Pool:            pool,
		Settings:        f.settings,
		Sessions:        sessions,
		PublicServerURL: "http://localhost:2552",
		Production:      true,
		SetupToken:      "0123456789abcdef0123456789abcdef",
	})
	log := logx.Discard()
	st, err := storage.New(testutil.Env(t, "postgres://unused", nil).Storage, pool, log)
	testutil.NoError(t, err)
	uploads := clipopstest.NewUploads(pool, st, clips.NewHub(pool, log), &f.media, log)
	router := httpx.NewRouter("/api/v1")
	adminusersapi.API{
		Pool:     pool,
		Sessions: sessions,
		Identity: f.identity,
		Accounts: accounts.New(accounts.Options{Pool: pool, Identity: f.identity, Storage: st, Uploads: uploads}),
	}.Register(router)

	f.Site = testutil.ServeSite(t, pool, httpx.PrivateByDefault(sessions.Attach(router)))
	f.adminID, f.admin = f.adminWithPasskey("root")
	user, userClient := f.NewUser(testutil.UserOptions{Username: "plain"})
	f.userID, f.user = user.ID, userClient
	return f
}

func (f *fixture) passkey(userID string) {
	f.T.Helper()
	f.Exec(`insert into user_passkey (user_id, credential_id, public_key, device_type)
	        values ($1, $2, 'pk', 'multiDevice')`, userID, auth.RandomToken(16))
}

// adminWithPasskey creates another active admin who can sign in, and a
// client signed in as them.
func (f *fixture) adminWithPasskey(username string) (string, *testutil.Client) {
	f.T.Helper()
	u := testutil.CreateUser(f.T, f.Pool, testutil.UserOptions{Username: username, Role: "admin"})
	f.passkey(u.ID)
	return u.ID, f.SignedIn(u.ID)
}

func (f *fixture) clip(authorID, status string, size int64) {
	f.T.Helper()
	f.Exec(`insert into clip (author_id, title, status, source_size_bytes) values ($1, 'clip', $2, $3)`,
		authorID, status, size)
}

type adminUser struct {
	ID                   string                            `json:"id"`
	Username             string                            `json:"username"`
	Image                *string                           `json:"image"`
	Groups               []identity.PermissionGroupSummary `json:"groups"`
	Permissions          []string                          `json:"permissions"`
	Status               string                            `json:"status"`
	DisabledAt           *string                           `json:"disabledAt"`
	AdminSuspendedAt     *string                           `json:"adminSuspendedAt"`
	CreatedAt            string                            `json:"createdAt"`
	StorageQuotaBytes    *int64                            `json:"storageQuotaBytes"`
	StorageQuotaOverride storage.QuotaRule                 `json:"storageQuotaOverride"`
	StorageUsedBytes     int64                             `json:"storageUsedBytes"`
	ClipCount            int64                             `json:"clipCount"`
	GroupsManaged        bool                              `json:"groupsManaged"`
	QuotaManaged         bool                              `json:"quotaManaged"`
}

func (f *fixture) groupID(slug string) string {
	f.T.Helper()
	return testutil.Value[string](f.T, f.Pool, `select id from permission_group where slug = $1`, slug)
}

func hasGroupSlug(u adminUser, slug string) bool {
	for _, g := range u.Groups {
		if g.Slug == slug {
			return true
		}
	}
	return false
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
	disabledAdmin := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Role: "admin", Status: "disabled"})
	disabled := f.SignedIn(disabledAdmin.ID)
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
			spectest.Check(t, f.Client.Do(op.method, op.path, op.body).Expect(t, 401), op.op)
			spectest.Check(t, f.user.Do(op.method, op.path, op.body).Expect(t, 403), op.op)
			spectest.Check(t, disabled.Do(op.method, op.path, op.body).Expect(t, 403), op.op)
		})
	}
	exists := testutil.Value[bool](t, f.Pool, `select exists (select 1 from "user" where id = $1)`, f.userID)
	if !exists {
		t.Fatal("a refused delete removed the user")
	}
}

func TestListAdminUsers(t *testing.T) {
	f := newFixture(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f.Exec(`update "user" set created_at = $1 where id = $2`, base, f.adminID)
	f.Exec(`update "user" set created_at = $1 where id = $2`, base.Add(time.Hour), f.userID)
	create := func(username string, created time.Time) string {
		u := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: username})
		f.Exec(`update "user" set created_at = $1 where id = $2`, created, u.ID)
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
	f.Exec(`update "user" set image = 'http://x/a.webp', storage_quota_mode = 'limit', storage_quota_bytes = 1000 where id = $1`, alice)
	f.Exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, tied[1])
	f.clip(alice, "ready", 100)
	f.clip(alice, "processing", 20)
	f.clip(alice, "failed", 7)                                                                                                        // neither counted nor stored
	f.Exec(`insert into clip (author_id, title, status, source_size_bytes, source_key) values ($1, 'clip', 'failed', 5, 'k')`, alice) // stored

	var want []string
	rows, err := f.Pool.Query(f.ctx, `select id::text from "user" order by created_at desc, id desc`)
	testutil.NoError(t, err)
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
		page := testutil.ReadJSON[userPage](t, res)
		if page.Total != 6 {
			t.Fatalf("total = %d", page.Total)
		}
		for _, u := range page.Items {
			got = append(got, u.ID)
			if u.ID == alice {
				if u.ClipCount != 2 || u.StorageUsedBytes != 125 || u.Image == nil ||
					u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 1000 || u.Status != "active" {
					t.Fatalf("alice = %+v", u)
				}
			}
			if u.ID == tied[1] && (u.Status != "disabled" || u.DisabledAt == nil || u.AdminSuspendedAt == nil) {
				t.Fatalf("bob = %+v", u)
			}
			if u.ID == f.adminID && (!hasGroupSlug(u, "admin") || u.CreatedAt != "2026-01-01T00:00:00.000Z") {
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
	f.T.Helper()
	return spectest.Check(f.T, client.Do("PATCH", "/api/v1/admin/users/"+id, body), "updateAdminUser")
}

func TestUpdateAdminUserFields(t *testing.T) {
	f := newFixture(t)
	f.clip(f.userID, "ready", 50)

	var u adminUser
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 5000}}).Expect(t, 200).JSON(t, &u)
	if u.ID != f.userID || u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 5000 ||
		u.StorageUsedBytes != 50 || u.ClipCount != 1 {
		t.Fatalf("quota update = %+v", u)
	}
	f.patch(f.admin, f.userID, json.RawMessage(`{"storageQuotaOverride":{"mode":"limit","bytes":1e3}}`)).Expect(t, 200).JSON(t, &u)
	if *u.StorageQuotaBytes != 1000 {
		t.Fatalf("1e3 = %d", *u.StorageQuotaBytes)
	}
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": int64(1<<53 - 1)}}).Expect(t, 200).JSON(t, &u)
	if *u.StorageQuotaBytes != 1<<53-1 {
		t.Fatalf("max quota = %d", *u.StorageQuotaBytes)
	}
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "unlimited", "bytes": nil}}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes != nil {
		t.Fatalf("unlimited quota = %v", *u.StorageQuotaBytes)
	}
	f.patch(f.admin, f.userID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "inherit"}}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes != nil {
		t.Fatalf("inherit quota = %v", *u.StorageQuotaBytes)
	}

	// Group changes, upper-case id normalised.
	adminGroupID := f.groupID("admin")
	memberGroupID := f.groupID("member")
	f.patch(f.admin, strings.ToUpper(f.userID), map[string]any{"groupIds": []string{adminGroupID}}).Expect(t, 200).JSON(t, &u)
	if !hasGroupSlug(u, "admin") || u.ID != f.userID {
		t.Fatalf("promote = %+v", u)
	}

	for _, bad := range []string{
		`{}`,
		`null`,
		`{"storageQuotaOverride":null}`,
		`{"storageQuotaOverride":{}}`,
		`{"storageQuotaOverride":{"mode":"bogus"}}`,
		`{"storageQuotaOverride":{"mode":"limit"}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":null}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":0}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":-5}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":1.5}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":9007199254740992}}`,
		`{"storageQuotaOverride":{"mode":"limit","bytes":"10"}}`,
		`{"storageQuotaOverride":{"mode":"unlimited","bytes":10}}`,
		`{"storageQuotaOverride":{"mode":"inherit","bytes":10}}`,
		`{"groupIds":["not-a-uuid"]}`,
		`{"groupIds":["00000000-0000-4000-8000-000000000000"]}`,
		`{"groupIds":null}`,
		`{"status":"banned"}`,
		`{"status":null,"storageQuotaOverride":{"mode":"limit","bytes":10}}`,
		`{"groupIds":`,
	} {
		res := f.patch(f.admin, f.userID, []byte(bad))
		res.ExpectError(t, 400, "validation_failed")
	}
	quota := testutil.Value[*int64](t, f.Pool, `select storage_quota_bytes from "user" where id = $1`, f.userID)
	if quota != nil {
		t.Fatalf("a refused update changed the quota to %d", *quota)
	}
	res := f.patch(f.admin, f.userID, json.RawMessage(`{}`))
	if !strings.Contains(string(res.Body), "No updates provided") {
		t.Fatalf("empty patch body = %s", res.Body)
	}

	f.patch(f.admin, unknownID, map[string]any{"groupIds": []string{memberGroupID}}).ExpectError(t, 404, "not_found")
	f.patch(f.admin, "not-a-uuid", map[string]any{"groupIds": []string{memberGroupID}}).ExpectIssue(t, "userId")
	f.patch(f.admin, unknownID, map[string]any{"status": "active"}).ExpectError(t, 404, "not_found")

	big := bytes.Repeat([]byte(" "), 1<<20+1)
	f.patch(f.admin, f.userID, big).ExpectError(t, 413, "payload_too_large")
}

func TestUpdateAdminUserStatus(t *testing.T) {
	f := newFixture(t)
	// A second session of the user, so suspension ends both.
	testutil.SessionCookie(t, f.Pool, f.userID)

	var u adminUser
	f.patch(f.admin, f.userID, map[string]any{"status": "disabled"}).Expect(t, 200).JSON(t, &u)
	if u.Status != "disabled" || u.DisabledAt == nil || u.AdminSuspendedAt == nil || *u.DisabledAt != *u.AdminSuspendedAt {
		t.Fatalf("suspend = %+v", u)
	}
	sessions := f.Count(`select count(*) from auth_session where user_id = $1`, f.userID)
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
	_, err := f.identity.Deletions().Run(f.ctx, f.userID, func(context.Context) (bool, error) {
		f.patch(f.admin, f.userID, map[string]any{"status": "active"}).ExpectError(t, 409, "account_deletion_in_progress")
		status := testutil.Value[string](t, f.Pool, `select status from "user" where id = $1`, f.userID)
		if status != "disabled" {
			t.Fatalf("status = %s after a refused reactivation", status)
		}
		// Other changes are not guarded.
		f.patch(f.admin, f.userID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 10}}).Expect(t, 200)
		return true, nil
	})
	testutil.NoError(t, err)

	f.patch(f.admin, f.userID, map[string]any{"status": "active"}).Expect(t, 200).JSON(t, &u)
	if u.Status != "active" || u.DisabledAt != nil || u.AdminSuspendedAt != nil {
		t.Fatalf("reactivate = %+v", u)
	}
}

func TestUpdateAdminUserLastAdmin(t *testing.T) {
	f := newFixture(t)
	memberGroupID := f.groupID("member")
	for _, body := range []map[string]any{
		{"groupIds": []string{memberGroupID}},
		{"status": "disabled"},
		{"groupIds": []string{memberGroupID}, "status": "disabled", "storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 10}},
	} {
		f.patch(f.admin, f.adminID, body).ExpectError(t, 400, "last_admin_sign_in")
	}

	// Another active admin without a sign-in method does not count.
	other := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: "other", Role: "admin"})
	f.patch(f.admin, f.adminID, map[string]any{"groupIds": []string{memberGroupID}}).ExpectError(t, 400, "last_admin_sign_in")
	// Nor does one whose passkey is unusable while passkeys are off.
	f.passkey(other.ID)
	f.settings.SetPasskeys(false)
	f.patch(f.admin, f.adminID, map[string]any{"status": "disabled"}).ExpectError(t, 400, "last_admin_sign_in")
	f.settings.SetPasskeys(true)

	isAdminActive := testutil.Value[bool](t, f.Pool, `
		select exists (
			select 1 from "user" u
			join user_group ug on ug.user_id = u.id
			join permission_group g on g.id = ug.group_id
			where u.id = $1 and u.status = 'active' and g.slug = 'admin'
		)`, f.adminID)
	if !isAdminActive {
		t.Fatal("admin lost status/group after refused changes")
	}

	// Quota changes on the last admin are fine.
	f.patch(f.admin, f.adminID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 10}}).Expect(t, 200)

	// With another admin who can sign in, demoting yourself works, and the
	// next admin request is refused.
	var u adminUser
	f.patch(f.admin, f.adminID, map[string]any{"groupIds": []string{memberGroupID}}).Expect(t, 200).JSON(t, &u)
	if hasGroupSlug(u, "admin") || !hasGroupSlug(u, "member") {
		t.Fatalf("self-demotion = %+v", u)
	}
	spectest.Check(t, f.admin.Get("/api/v1/admin/users").Expect(t, 403), "listAdminUsers")

	// Now "other" is the last admin and cannot be suspended.
	otherClient := f.SignedIn(other.ID)
	f.patch(otherClient, other.ID, map[string]any{"status": "disabled"}).ExpectError(t, 400, "last_admin_sign_in")
	status := testutil.Value[string](t, f.Pool, `select status from "user" where id = $1`, other.ID)
	if status != "active" {
		t.Fatalf("last admin status = %s", status)
	}
}

func TestUpdateAdminUserConcurrentDemotions(t *testing.T) {
	f := newFixture(t)
	adminGroupID := f.groupID("admin")
	memberGroupID := f.groupID("member")
	bID, b := f.adminWithPasskey("second")
	for round := 0; round < 10; round++ {
		f.Exec(`delete from user_group where user_id = any($1::uuid[])`, []string{f.adminID, bID})
		f.Exec(`insert into user_group (user_id, group_id) select unnest($1::uuid[]), $2`, []string{f.adminID, bID}, adminGroupID)
		results := testutil.ConcurrentRequests(t, 2, func(i int) (*testutil.Response, error) {
			client, target := f.admin, bID
			if i == 1 {
				client, target = b, f.adminID
			}
			return client.Request("PATCH", "/api/v1/admin/users/"+target, map[string]any{"groupIds": []string{memberGroupID}})
		})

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
		admins := f.Count(`
			select count(*) from "user" u
			where u.status = 'active'
			  and exists (select 1 from user_group ug join permission_group g on g.id = ug.group_id where ug.user_id = u.id and g.slug = 'admin')`)
		if ok != 1 || admins != 1 {
			t.Fatalf("round %d: %d demotions succeeded, %d admins left", round, ok, admins)
		}
	}
}

func TestPermissionGroupsAndAntiEscalation(t *testing.T) {
	f := newFixture(t)
	// List built-in groups.
	var list struct {
		Items []identity.PermissionGroup `json:"items"`
	}
	spectest.Check(t, f.admin.Get("/api/v1/admin/groups").Expect(t, 200), "listAdminGroups").JSON(t, &list)
	if len(list.Items) != 4 {
		t.Fatalf("built-in groups = %d, want 4", len(list.Items))
	}

	// Create custom group with users:manage + member perms (not instance:manage).
	var userMgrGroup identity.PermissionGroup
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug":           "user-managers",
		"name":           "User Managers",
		"permissions":    []string{auth.PermClipsRead, auth.PermUsersManage},
		"oidcClaimValue": "Funkbild User Managers",
	}).Expect(t, 201), "createAdminGroup").JSON(t, &userMgrGroup)

	// Duplicate slug fails with 409.
	spectest.CheckError(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug":        "user-managers",
		"name":        "Duplicate",
		"permissions": []string{auth.PermClipsRead},
	}), "createAdminGroup", 409, "group_slug_taken")

	// System admin group cannot be deleted or stripped of admin permissions.
	adminGroupID := f.groupID("admin")
	spectest.Check(t, f.admin.Do("DELETE", "/api/v1/admin/groups/"+adminGroupID, nil).Expect(t, 400), "deleteAdminGroup")
	spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+adminGroupID, map[string]any{
		"permissions": []string{auth.PermClipsRead},
	}).Expect(t, 400), "updateAdminGroup")

	// Assign user-managers group to a new user and verify anti-escalation.
	mgr := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: "mgr", Groups: []string{"user-managers"}})
	mgrClient := f.SignedIn(mgr.ID)
	viewerGroupID := f.groupID("viewer")
	// Can list groups and users, cannot create groups.
	spectest.Check(t, mgrClient.Get("/api/v1/admin/groups").Expect(t, 200), "listAdminGroups")
	spectest.Check(t, mgrClient.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug": "nope", "name": "Nope", "permissions": []string{auth.PermClipsRead},
	}).Expect(t, 403), "createAdminGroup")
	// Cannot grant admin group (lacks instance:manage) or touch the admin user.
	f.patch(mgrClient, f.userID, map[string]any{"groupIds": []string{adminGroupID}}).Expect(t, 403)
	f.patch(mgrClient, f.adminID, map[string]any{"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 100}}).Expect(t, 403)
	// Can manage a viewer user within own permissions.
	target := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: "v", Groups: []string{"viewer"}})
	f.patch(mgrClient, target.ID, map[string]any{"groupIds": []string{viewerGroupID}}).Expect(t, 403) // viewer has profile:write which mgr lacks
	// Update user-managers to include profile:write, then mgr can assign viewer!
	spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+userMgrGroup.ID, map[string]any{
		"permissions": []string{auth.PermClipsRead, auth.PermProfileWrite, auth.PermUsersManage},
	}).Expect(t, 200), "updateAdminGroup")
	f.patch(mgrClient, target.ID, map[string]any{"groupIds": []string{viewerGroupID}}).Expect(t, 200)

	// Delete custom group.
	spectest.Check(t, f.admin.Do("DELETE", "/api/v1/admin/groups/"+userMgrGroup.ID, nil).Expect(t, 204), "deleteAdminGroup")

	// A default group cannot make every new account a manager, so the admin
	// group can never be one.
	spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+adminGroupID, map[string]any{
		"isDefault": true,
	}), "updateAdminGroup").ExpectIssue(t, "isDefault")
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug": "everyone-manages", "name": "Everyone manages", "isDefault": true,
		"permissions": []string{auth.PermClipsRead, auth.PermUsersManage},
	}), "createAdminGroup").ExpectIssue(t, "isDefault")
	spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+f.groupID("member"), map[string]any{
		"permissions": []string{auth.PermClipsRead, auth.PermInstanceManage},
	}), "updateAdminGroup").ExpectIssue(t, "isDefault")

	// instance:manage alone manages groups, but only within its own
	// permissions: it cannot widen its group, nor touch a group above it.
	var configGroup identity.PermissionGroup
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug": "config", "name": "Config", "permissions": []string{auth.PermClipsRead, auth.PermInstanceManage},
	}).Expect(t, 201), "createAdminGroup").JSON(t, &configGroup)
	cfg := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: "cfg", Groups: []string{"config"}})
	cfgClient := f.SignedIn(cfg.ID)
	spectest.CheckError(t, cfgClient.Do("PATCH", "/api/v1/admin/groups/"+configGroup.ID, map[string]any{
		"permissions": []string{auth.PermClipsRead, auth.PermInstanceManage, auth.PermUsersManage},
	}), "updateAdminGroup", 403, "forbidden")
	spectest.CheckError(t, cfgClient.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug": "mods2", "name": "Mods", "permissions": []string{auth.PermClipsModerate},
	}), "createAdminGroup", 403, "forbidden")
	spectest.CheckError(t, cfgClient.Do("PATCH", "/api/v1/admin/groups/"+adminGroupID, map[string]any{
		"oidcClaimValue": "everyone",
	}), "updateAdminGroup", 403, "forbidden")
	spectest.CheckError(t, cfgClient.Do("DELETE", "/api/v1/admin/groups/"+f.groupID("moderator"), nil), "deleteAdminGroup", 403, "forbidden")
	var readers identity.PermissionGroup
	spectest.Check(t, cfgClient.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug": "readers", "name": "Readers", "permissions": []string{auth.PermClipsRead},
	}).Expect(t, 201), "createAdminGroup").JSON(t, &readers)
	spectest.Check(t, cfgClient.Do("PATCH", "/api/v1/admin/groups/"+readers.ID, map[string]any{
		"name": "Read only",
	}).Expect(t, 200), "updateAdminGroup")
	spectest.Check(t, cfgClient.Do("DELETE", "/api/v1/admin/groups/"+readers.ID, nil).Expect(t, 204), "deleteAdminGroup")
}

func TestDeleteAdminUser(t *testing.T) {
	f := newFixture(t)
	f.clip(f.userID, "ready", 50)
	f.media.BeforeStop = func(ctx context.Context, clipID string) error {
		if ctx.Done() != nil {
			return fmt.Errorf("request cancellation could interrupt deletion")
		}
		var suspended bool
		err := f.Pool.QueryRow(ctx, `select u.admin_suspended_at is not null and u.deletion_requested_at is not null
			from clip c join "user" u on u.id = c.author_id where c.id = $1`, clipID).Scan(&suspended)
		if err == nil && !suspended {
			return fmt.Errorf("clip deletion before admin suspension")
		}
		return err
	}
	del := func(id string) *testutil.Response {
		return spectest.Check(t, f.admin.Do("DELETE", "/api/v1/admin/users/"+id, nil), "deleteAdminUser")
	}
	res := del(strings.ToUpper(f.userID)).Expect(t, 204)
	if _, stopped := f.media.Snapshot(); len(stopped) != 1 {
		t.Fatalf("media stopped for %v", stopped)
	}
	if len(res.Body) != 0 {
		t.Fatalf("204 body = %q", res.Body)
	}
	exists := testutil.Value[bool](t, f.Pool, `select exists (select 1 from "user" where id = $1)`, f.userID)
	if exists {
		t.Fatal("user still exists")
	}

	// Not idempotent.
	del(f.userID).ExpectError(t, 404, "not_found")
	del(unknownID).ExpectError(t, 404, "not_found")
	del("nope").ExpectIssue(t, "userId")

	// The last admin who can sign in cannot be deleted, not even by
	// themselves.
	del(f.adminID).ExpectError(t, 400, "last_admin_sign_in")
	status := testutil.Value[string](t, f.Pool, `select status from "user" where id = $1`, f.adminID)
	if status != "active" {
		t.Fatalf("admin status = %s after refused delete", status)
	}
	otherID, _ := f.adminWithPasskey("heir")
	del(f.adminID).Expect(t, 204)
	exists = testutil.Value[bool](t, f.Pool, `select exists (select 1 from "user" where id = $1)`, otherID)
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
	testutil.NoError(t, err)
	if d := time.Until(at) - want; d > time.Minute || d < -time.Minute {
		t.Fatalf("expires at %s, want about now + %s", link.ExpiresAt, want)
	}
}

func (f *fixture) live(token string) *identity.PasskeyLink {
	f.T.Helper()
	link, err := f.identity.FindPasskeyLink(f.ctx, token)
	testutil.NoError(f.T, err)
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
	stored := f.Count(`select count(*) from auth_challenge where identifier = any($1) or challenge = any($1)`, []string{a, b})
	if stored != 0 {
		t.Fatal("a raw invite token is stored")
	}
	stored = f.Count(`select count(*) from auth_challenge where purpose = 'passkey-link' and identifier = $1 and user_id is null`, auth.HashToken(a))
	if stored != 1 {
		t.Fatalf("hashed invite rows = %d", stored)
	}

	f.settings.SetPasskeys(false)
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/invites", nil), "createAdminInvite").ExpectError(t, 400, "passkeys_disabled")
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
	f.Exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, f.userID)
	create(f.userID).Expect(t, 200)

	create(unknownID).ExpectError(t, 404, "not_found")
	create("not-a-uuid").ExpectIssue(t, "userId")

	// passkeys_disabled comes before the lookup.
	f.settings.SetPasskeys(false)
	create(f.userID).ExpectError(t, 400, "passkeys_disabled")
	create(unknownID).ExpectError(t, 400, "passkeys_disabled")
	// A malformed id is refused first.
	create("not-a-uuid").ExpectIssue(t, "userId")
}

func TestGroupStorageQuotasAndPrecedence(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) {
		s.DefaultQuota = new(int64(1000))
		s.OIDC.Enabled = true
		s.OIDC.ManageQuotas = true
	})

	// Create two groups with different limits and one unlimited group.
	var small, large, vip identity.PermissionGroup
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug":         "small",
		"name":         "Small",
		"permissions":  []string{auth.PermClipsRead},
		"storageQuota": map[string]any{"mode": "limit", "bytes": 2000},
	}).Expect(t, 201), "createAdminGroup").JSON(t, &small)
	if !small.StorageQuota.Equal(storage.LimitQuotaRule(2000)) {
		t.Fatalf("small group quota = %+v", small.StorageQuota)
	}

	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug":         "large",
		"name":         "Large",
		"permissions":  []string{auth.PermClipsRead},
		"storageQuota": map[string]any{"mode": "limit", "bytes": 8000},
	}).Expect(t, 201), "createAdminGroup").JSON(t, &large)

	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/groups", map[string]any{
		"slug":         "vip",
		"name":         "VIP",
		"permissions":  []string{auth.PermClipsRead},
		"storageQuota": map[string]any{"mode": "unlimited"},
	}).Expect(t, 201), "createAdminGroup").JSON(t, &vip)
	if !vip.StorageQuota.Equal(storage.UnlimitedQuotaRule()) {
		t.Fatalf("vip group quota = %+v", vip.StorageQuota)
	}

	// Invalid group quota payloads are rejected.
	for _, bad := range []map[string]any{
		{"mode": "limit"},
		{"mode": "limit", "bytes": 0},
		{"mode": "unlimited", "bytes": 100},
		{"mode": "inherit", "bytes": 100},
		{"mode": "other"},
	} {
		spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+small.ID, map[string]any{
			"storageQuota": bad,
		}), "updateAdminGroup").ExpectError(t, 400, "validation_failed")
	}

	// Assign small + large -> most generous (8000) applies.
	var u adminUser
	f.patch(f.admin, f.userID, map[string]any{"groupIds": []string{small.ID, large.ID}}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 8000 || !u.StorageQuotaOverride.Equal(storage.InheritQuotaRule()) || u.QuotaManaged {
		t.Fatalf("multi-group user = %+v", u)
	}

	// Raising small above large updates the user's effective quota live.
	spectest.Check(t, f.admin.Do("PATCH", "/api/v1/admin/groups/"+small.ID, map[string]any{
		"storageQuota": map[string]any{"mode": "limit", "bytes": 12000},
	}).Expect(t, 200), "updateAdminGroup")
	f.patch(f.admin, f.userID, map[string]any{"groupIds": []string{small.ID, large.ID}}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 12000 {
		t.Fatalf("after raising group quota = %+v", u)
	}

	// User override takes precedence over group quota (even when smaller than vip/unlimited).
	f.patch(f.admin, f.userID, map[string]any{
		"groupIds":             []string{vip.ID},
		"storageQuotaOverride": map[string]any{"mode": "limit", "bytes": 3000},
	}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 3000 || !u.StorageQuotaOverride.Equal(storage.LimitQuotaRule(3000)) {
		t.Fatalf("user override over vip = %+v", u)
	}

	// Resetting override back to inherit restores vip's unlimited quota.
	f.patch(f.admin, f.userID, map[string]any{
		"storageQuotaOverride": map[string]any{"mode": "inherit"},
	}).Expect(t, 200).JSON(t, &u)
	if u.StorageQuotaBytes != nil || !u.StorageQuotaOverride.Equal(storage.InheritQuotaRule()) {
		t.Fatalf("inherit from vip = %+v", u)
	}

	// Linking an OIDC account of the provider sets quotaManaged while
	// manageQuotas is on; one of another issuer never syncs.
	identitytest.LinkFrom(t, f.Pool, f.userID, "https://old.example.com", "sub-linked")
	f.patch(f.admin, f.userID, map[string]any{"groupIds": []string{large.ID}}).Expect(t, 200).JSON(t, &u)
	if u.QuotaManaged {
		t.Fatalf("user of another provider = %+v", u)
	}
	identitytest.Link(t, f.Pool, f.userID, "sub-linked")
	f.patch(f.admin, f.userID, map[string]any{"groupIds": []string{large.ID}}).Expect(t, 200).JSON(t, &u)
	if !u.QuotaManaged || u.StorageQuotaBytes == nil || *u.StorageQuotaBytes != 8000 {
		t.Fatalf("linked user = %+v", u)
	}
}
