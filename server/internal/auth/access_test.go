package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const (
	challenge    = `Bearer realm="funkbild"`
	invalidToken = challenge + `, error="invalid_token", error_description="The token is unknown, expired or revoked"`
	narrowScope  = challenge + `, error="insufficient_scope"`
)

// group creates a permission group and returns its slug.
func group(t *testing.T, pool *pgxpool.Pool, slug string, perms ...string) string {
	t.Helper()
	testutil.Exec(t, pool, `insert into permission_group (slug, name, permissions) values ($1, $1, $2)`, slug, perms)
	return slug
}

func TestChallenges(t *testing.T) {
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	gate := true
	router := httpx.NewRouter("")
	ok := func(w http.ResponseWriter, _ *http.Request) error { return httpx.NoContent(w) }
	for path, use := range map[string]httpx.Middleware{
		"/web":    sessions.RequireWeb(),
		"/bearer": sessions.RequireBearer(),
		"/active": sessions.RequireActive(),
		"/write":  sessions.RequireAnyPerm(auth.PermClipsWrite, auth.PermClipsModerate),
		"/manage": sessions.RequirePerm(auth.PermInstanceManage),
		"/browse": sessions.BrowseGate(func() bool { return gate }),
	} {
		router.Handle(path[1:], "GET", path, ok, httpx.Use(use))
	}
	anon := testutil.Serve(t, sessions.Attach(router))
	member := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabled := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	browser := anon.NewBrowser(testutil.SessionCookie(t, pool, member.ID))
	unknown := anon.Native("no-such-token")
	unknownPAT := anon.Native(auth.APITokenPrefix + "nope")
	uploader := anon.Native(testutil.APIToken(t, pool, member.ID, auth.PermClipsUploadDraft))
	device := anon.Native(testutil.DeviceToken(t, pool, member.ID, auth.PermClipsUploadDraft))
	// The cookie would do, but a request that presents a token is judged by it.
	mixed := anon.NewBrowser(testutil.SessionCookie(t, pool, member.ID))
	mixed.Header.Set("Authorization", "Bearer no-such-token")
	basic := anon.NewBrowser()
	basic.Header.Set("Authorization", "Basic dTpw")

	for _, tc := range []struct {
		name, path string
		client     *testutil.Client
		status     int
		want       string
	}{
		{"nothing sent", "/active", anon, 401, challenge},
		{"nothing sent, bearer only", "/bearer", anon, 401, challenge},
		{"nothing sent, permission", "/write", anon, 401, challenge},
		{"another scheme", "/active", basic, 401, challenge},
		{"cookie on a bearer route", "/bearer", browser, 401, challenge},
		{"unknown device token", "/active", unknown, 401, invalidToken},
		{"unknown API token", "/bearer", unknownPAT, 401, invalidToken},
		{"unknown token beside a cookie", "/active", mixed, 401, invalidToken},
		// A Bearer token is no way into a browser-only route.
		{"cookie only, nothing sent", "/web", anon, 401, ""},
		{"cookie only, live token", "/web", uploader, 401, ""},
		{"cookie only, unknown token", "/web", unknown, 401, ""},

		{"narrow API token", "/write", uploader, 403, narrowScope + `, scope="clips:write"`},
		{"narrow device token", "/write", device, 403, narrowScope + `, scope="clips:write"`},
		// No token of a member can carry the permission, so none is named.
		{"account without the permission", "/manage", uploader, 403, narrowScope},
		{"browser without the permission", "/manage", browser, 403, ""},
		{"disabled account", "/active", anon.Native(testutil.APIToken(t, pool, disabled.ID, auth.PermClipsRead)), 403, ""},

		{"gate, nothing sent", "/browse", anon, 401, challenge},
		{"gate, unknown token", "/browse", unknown, 401, invalidToken},
		{"gate, narrow token", "/browse", uploader, 401, narrowScope + `, scope="clips:read"`},
		{"gate, browser", "/browse", browser, 204, ""},
	} {
		res := tc.client.Get(tc.path)
		if got := res.Header.Get("WWW-Authenticate"); res.StatusCode != tc.status || got != tc.want {
			t.Errorf("%s: %d %q, want %d %q", tc.name, res.StatusCode, got, tc.status, tc.want)
		}
		if code := map[int]string{401: "unauthorized", 403: "forbidden"}[tc.status]; res.ErrorCode() != code {
			t.Errorf("%s: code %q, want %q", tc.name, res.ErrorCode(), code)
		}
	}

	gate = false
	for name, client := range map[string]*testutil.Client{"anonymous": anon, "unknown token": unknown, "narrow token": uploader} {
		if res := client.Get("/browse"); res.StatusCode != 204 || res.Header.Get("WWW-Authenticate") != "" {
			t.Errorf("open browsing, %s: %d %v", name, res.StatusCode, res.Header)
		}
	}
}

// StillAllowed answers what a new request with the same credential would get.
func TestStillAllowed(t *testing.T) {
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	router := httpx.NewRouter("")
	// The handler applies change after the middleware admitted the request.
	var change func()
	handler := func(w http.ResponseWriter, r *http.Request) error {
		change()
		allowed, err := sessions.StillAllowed(r)
		if err != nil {
			return err
		}
		return httpx.OK(w, allowed)
	}
	queue := sessions.RequireAnyPerm(auth.PermClipsRead, auth.PermClipsUploadDraft)
	router.Handle("queue", "GET", "/queue", handler, httpx.Use(queue))
	router.Handle("nested", "GET", "/nested", handler, httpx.Use(sessions.RequirePerm(auth.PermProfileWrite), queue))
	client := testutil.Serve(t, sessions.Attach(router))

	reader := group(t, pool, "reader", auth.PermClipsRead)
	profile := group(t, pool, "profile", auth.PermProfileWrite)
	for _, tc := range []struct {
		name, path, sql string
		want            bool
	}{
		{"nothing changed", "/queue", ``, true},
		{"an unrelated permission left", "/queue", `delete from user_group where user_id = $1 and group_id = (select id from permission_group where slug = 'profile')`, true},
		{"the group left", "/queue", `delete from user_group where user_id = $1 and group_id = (select id from permission_group where slug = 'reader')`, false},
		{"the group lost the permission", "/queue", `update permission_group set permissions = array['profile:write'] where slug = 'reader' and $1::uuid is not null`, false},
		{"the group swapped it for the alternative", "/queue", `update permission_group set permissions = array['clips:upload_draft'] where slug = 'reader' and $1::uuid is not null`, true},
		{"the outer middleware's permission left", "/nested", `delete from user_group where user_id = $1 and group_id = (select id from permission_group where slug = 'profile')`, false},
		{"the account was disabled", "/queue", `update "user" set status = 'disabled', disabled_at = now() where id = $1`, false},
		{"the credential was revoked", "/queue", `with s as (delete from auth_session where user_id = $1) delete from api_token where user_id = $1`, false},
		{"the credential expired", "/queue", `with s as (update auth_session set expires_at = now() - interval '1 second' where user_id = $1)
			update api_token set expires_at = now() - interval '1 second' where user_id = $1`, false},
		{"the account was deleted", "/queue", `delete from "user" where id = $1`, false},
	} {
		for _, kind := range []string{"cookie", "device", "api token"} {
			user := testutil.CreateUser(t, pool, testutil.UserOptions{Groups: []string{reader, profile}})
			perms := []string{auth.PermClipsRead, auth.PermClipsUploadDraft, auth.PermProfileWrite}
			caller := client
			switch kind {
			case "cookie":
				caller = client.NewBrowser(testutil.SessionCookie(t, pool, user.ID))
			case "device":
				caller = client.Native(testutil.DeviceToken(t, pool, user.ID, perms...))
			default:
				caller = client.Native(testutil.APIToken(t, pool, user.ID, perms...))
			}
			change = func() {
				if tc.sql != "" {
					testutil.Exec(t, pool, tc.sql, user.ID)
				}
			}
			var allowed bool
			caller.Get(tc.path).Expect(t, 200).JSON(t, &allowed)
			if allowed != tc.want {
				t.Errorf("%s, %s: allowed = %v", tc.name, kind, allowed)
			}
			testutil.Exec(t, pool, `update permission_group set permissions = array['clips:read'] where slug = 'reader'`)
		}
	}
}

// The access a route is registered with is what the spec is compared to, so a
// handler may not read a credential the registration leaves out.
func TestUndeclaredCredentialPanics(t *testing.T) {
	sessions := testutil.Sessions(testutil.DB(t))
	read := map[string]func(*http.Request) error{
		"Get":        func(r *http.Request) error { _, err := sessions.Get(r); return err },
		"GetWeb":     func(r *http.Request) error { _, err := sessions.GetWeb(r); return err },
		"GetBearer":  func(r *http.Request) error { _, err := sessions.GetBearer(r); return err },
		"ReadViewer": func(r *http.Request) error { _, err := sessions.ReadViewer(r); return err },
	}
	for name, tc := range map[string]struct {
		use     []httpx.Middleware
		allowed string
	}{
		"nothing":      {nil, ""},
		"browser only": {[]httpx.Middleware{sessions.OptionalWeb()}, "GetWeb"},
		"both":         {[]httpx.Middleware{sessions.Optional()}, "Get GetWeb GetBearer ReadViewer"},
		"browse gate":  {[]httpx.Middleware{sessions.BrowseGate(func() bool { return false })}, "Get GetWeb GetBearer ReadViewer"},
	} {
		for method, call := range read {
			panicked := false
			router := httpx.NewRouter("")
			router.Handle("op", "GET", "/", func(w http.ResponseWriter, r *http.Request) error {
				defer func() { panicked = recover() != nil }()
				return call(r)
			}, httpx.Use(tc.use...))
			httpx.ObserveWithTimeouts(logx.Discard(), httpx.DefaultTimeouts, sessions.Attach(router)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
			allowed := false
			for _, m := range strings.Fields(tc.allowed) {
				allowed = allowed || m == method
			}
			if panicked == allowed {
				t.Errorf("%s: %s panicked = %v", name, method, panicked)
			}
		}
	}
}
