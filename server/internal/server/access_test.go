package server_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Every operation, sent with each kind of credential, is refused or admitted
// as its registration says. TestRoutesMatchSpec compares the registration with
// the spec, and spectest.Check each response, so the three agree.
func TestAccessMatrix(t *testing.T) {
	x := startTestApp(t, testutil.DatabaseURL(t), map[string]string{
		"FUNKBILD_TRUSTED_PROXIES":        "127.0.0.1,::1",
		"FUNKBILD_REQUIRE_AUTH_TO_BROWSE": "true",
	})
	admin := testutil.CreateUser(t, x.app.DB, testutil.UserOptions{Role: "admin"})
	disabled := testutil.CreateUser(t, x.app.DB, testutil.UserOptions{Role: "admin", Status: "disabled"})
	bearer := func(token string) *testutil.Client { return x.browser().Native(token) }

	for _, route := range x.app.Router.Routes() {
		access := route.Access
		path := "/api/v1" + pathParam.ReplaceAllString(route.Path, "00000000-0000-4000-8000-000000000000")
		// send makes the request without a usable body. The access check comes
		// first, so it decides between these statuses and any other.
		send := func(client *testutil.Client, method string) *testutil.Response {
			t.Helper()
			res := client.Do(method, path, map[string]any{})
			return spectest.Check(t, res, route.OperationID)
		}
		refused := func(who string, client *testutil.Client, status int, challenge string) {
			t.Helper()
			res := send(client, route.Method)
			got := res.Header.Get("WWW-Authenticate")
			if res.StatusCode != status || !strings.HasPrefix(got, challenge) || challenge == "" && got != "" {
				t.Errorf("%s, %s: %d %q, want %d %q", route.OperationID, who, res.StatusCode, got, status, challenge)
			}
			if code := map[int]string{401: "unauthorized", 403: "forbidden"}[status]; res.ErrorCode() != code {
				t.Errorf("%s, %s: code %q, want %q", route.OperationID, who, res.ErrorCode(), code)
			}
		}
		admitted := func(who string, client *testutil.Client) {
			t.Helper()
			method := route.Method
			if method == "GET" {
				method = "HEAD" // the event stream would not end
			}
			if status := send(client, method).StatusCode; status == 401 || status == 403 {
				t.Errorf("%s, %s: %d", route.OperationID, who, status)
			}
		}

		const plain, invalid, narrow = `Bearer realm="funkbild"`,
			`Bearer realm="funkbild", error="invalid_token"`, `Bearer realm="funkbild", error="insufficient_scope", scope="`
		gated := len(access.BrowsePermissions) > 0
		switch {
		case access.Required && !access.Bearer:
			refused("anonymous", x.browser(), 401, "")
			refused("a Bearer token", bearer(testutil.APIToken(t, x.app.DB, admin.ID, auth.PermAll.Names()...)), 401, "")
		case access.Required || gated:
			refused("anonymous", x.browser(), 401, plain)
			refused("an unknown token", bearer("no-such-token"), 401, invalid)
		default:
			continue
		}
		if access.Required && !access.Cookie {
			refused("a browser session", asBrowser(t, x, admin.ID), 401, plain)
		}
		if access.Required && access.Cookie && access.Bearer {
			// The gate comes first and answers 401 to any inactive account.
			status, challenge := 403, ""
			if gated {
				status, challenge = 401, plain
			}
			refused("a disabled account", asBrowser(t, x, disabled.ID), status, challenge)
		}
		if !access.Bearer {
			continue
		}

		enough := slices.Concat(access.BrowsePermissions, access.Permissions)
		for _, group := range enough {
			// Every permission but this group's.
			rest := slices.DeleteFunc(auth.PermAll.Names(), func(p string) bool { return implied(p, group) })
			status := 403
			if slices.ContainsFunc(access.BrowsePermissions, func(gate []string) bool {
				return !slices.ContainsFunc(rest, func(p string) bool { return implied(p, gate) })
			}) {
				status = 401 // the gate comes first
			}
			token := testutil.APIToken(t, x.app.DB, admin.ID, rest...)
			refused("a token without "+strings.Join(group, " or "), bearer(token), status, narrow+group[0]+`"`)
		}
		for _, perms := range choices(enough) {
			if len(perms) == 0 { // any token will do
				perms = []string{auth.PermClipsRead}
			}
			token := testutil.APIToken(t, x.app.DB, admin.ID, perms...)
			admitted(fmt.Sprintf("a token with only %v", perms), bearer(token))
		}
	}
}

func asBrowser(t *testing.T, x *e2e, userID string) *testutil.Client {
	t.Helper()
	client := x.base.NewBrowser(testutil.SessionCookie(t, x.app.DB, userID))
	client.Header = x.browser().Header
	return client
}

// implied reports whether holding perm satisfies group.
func implied(perm string, group []string) bool {
	set, _ := auth.ParsePermSet([]string{perm})
	return set.HasAny(group...)
}

// choices lists the ways to take one permission from each group.
func choices(groups [][]string) [][]string {
	out := [][]string{nil}
	for _, group := range groups {
		var next [][]string
		for _, chosen := range out {
			for _, perm := range group {
				next = append(next, append(slices.Clone(chosen), perm))
			}
		}
		out = next
	}
	return out
}

// Every write refuses a page on another site before looking at the caller.
func TestCrossSiteWritesAreRefused(t *testing.T) {
	x := startTestApp(t, testutil.DatabaseURL(t), map[string]string{"TRUSTED_ORIGINS": "https://app.example"})
	page := x.base.NewBrowser()
	page.Header.Set("Sec-Fetch-Site", "cross-site")
	page.Header.Set("Origin", "https://app.example")
	for _, route := range x.app.Router.Routes() {
		if route.Method == "GET" {
			continue
		}
		path := "/api/v1" + pathParam.ReplaceAllString(route.Path, "x")
		res := spectest.Check(t, page.Do(route.Method, path, map[string]any{}).Expect(t, 403), route.OperationID)
		if !strings.Contains(res.ErrorMessage(t), "same site") {
			t.Errorf("%s: %s", route.OperationID, res.Body)
		}
		preflight := page.Do("OPTIONS", path, nil, "Access-Control-Request-Method", route.Method)
		if preflight.StatusCode != 403 || preflight.Header.Get("Access-Control-Allow-Methods") != "" {
			t.Errorf("%s: preflight %d %v", route.OperationID, preflight.StatusCode, preflight.Header)
		}
	}
}
