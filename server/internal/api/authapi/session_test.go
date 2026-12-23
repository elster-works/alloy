package authapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// getSession answers for the browser and /auth/token for the token, whatever
// else the request carries.
func TestSessionReadsPerCredential(t *testing.T) {
	f := newFixture(t)
	person := f.user(testutil.UserOptions{})
	other := f.user(testutil.UserOptions{})
	const path = "/api/v1/auth/session"
	for kind, token := range map[string]string{
		"device":    testutil.DeviceToken(t, f.Pool, other.ID, auth.PermClipsRead),
		"API token": testutil.APIToken(t, f.Pool, other.ID, auth.PermClipsRead),
		"unknown":   "no-such-token",
	} {
		authorization := []string{"Authorization", "Bearer " + token}
		both := f.SignedIn(person.ID)
		var session struct{ User struct{ ID string } }
		res := spectest.Check(t, both.Get(path, authorization...).Expect(t, 200), "getSession")
		res.JSON(t, &session)
		if session.User.ID != person.ID || res.Cookie(auth.SessionCookie) == nil {
			t.Errorf("%s beside a cookie: %s, cookies %v", kind, res.Body, res.Cookies())
		}
		res = spectest.Check(t, f.Client.NewBrowser().Get(path, authorization...).Expect(t, 200), "getSession")
		if strings.TrimSpace(string(res.Body)) != "null" || len(res.Cookies()) != 0 {
			t.Errorf("%s alone: %s, cookies %v", kind, res.Body, res.Cookies())
		}

		res = spectest.Check(t, both.Get(tokenStatusPath, authorization...), "getCurrentToken")
		if kind == "unknown" {
			res.Expect(t, 401)
			continue
		}
		var status tokenStatus
		res.Expect(t, 200).JSON(t, &status)
		if status.User.ID != other.ID {
			t.Errorf("%s: /auth/token answers for %s", kind, status.User.ID)
		}
	}
}

func TestGetSession(t *testing.T) {
	f := newFixture(t)

	// No cookie: null and no cookie work at all.
	res := f.call(f.Client, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	if string(res.Body) != "null\n" || len(res.Cookies()) != 0 {
		t.Fatalf("anonymous session: %q, cookies %v", res.Body, res.Cookies())
	}

	// A valid session is returned and its cookies renewed with the same token.
	user := f.user(testutil.UserOptions{})
	cookieValue := testutil.SessionCookie(t, f.Pool, user.ID)
	browser := f.NewBrowser(cookieValue)
	res = f.call(browser, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	if s := testutil.ReadJSON[identitytest.Session](t, res); s.User.ID != user.ID {
		t.Fatalf("session user %q, want %q", s.User.ID, user.ID)
	}
	renewed := expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	if renewed.Value != cookieValue.Value {
		t.Fatal("getSession rotated the token")
	}
	expectCookie(t, res, auth.AuthMarkerCookie, "/", 34560000, false)

	// A disabled account's session is still returned.
	f.selfDisable(user.ID)
	res = f.call(browser, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	if s := testutil.ReadJSON[identitytest.Session](t, res); s.User.Status != "disabled" {
		t.Fatalf("disabled session status %q", s.User.Status)
	}

	// A cookie naming no session: null, and the session cookies are cleared.
	stale := f.NewBrowser(&http.Cookie{Name: auth.SessionCookie, Value: "nope", Path: "/"})
	res = f.call(stale, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	if string(res.Body) != "null\n" {
		t.Fatalf("stale session: %q", res.Body)
	}
	expectCookie(t, res, auth.SessionCookie, "/", -1, true)
	expectCookie(t, res, auth.AuthMarkerCookie, "/", -1, true)
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
}

func TestSignOut(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.SignedIn(user.ID)

	res := f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	expectCookie(t, res, auth.SessionCookie, "/", -1, true)
	expectCookie(t, res, auth.AuthMarkerCookie, "/", -1, true)
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
	expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", -1, true)
	if n := f.Count(`select count(*) from auth_session where user_id = $1`, user.ID); n != 0 {
		t.Fatalf("%d sessions left after sign-out", n)
	}
	// Without a session it is still fine.
	f.call(f.Client, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	// The same-origin check comes from the server's CSRF middleware, not
	// this package; 403 is not reachable here.
}

func TestReactivateAccount(t *testing.T) {
	f := newFixture(t)
	browser := f.NewBrowser()
	a := newAuthenticator(t)
	s := f.signUp(browser, a, "reactivator")
	f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)

	// No reactivation cookie.
	res := f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil)
	res.ExpectError(t, 400, "bad_request")
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)

	signInFor409 := func() {
		t.Helper()
		opts := identitytest.StartSignIn(t, browser)
		res := f.call(browser, "finishPasskeySignIn", "POST", "/api/v1/auth/passkey/sign-in/verify", a.Assert(t, opts))
		res.ExpectError(t, 409, "account_reactivation_required")
		expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", 600, true)
		if res.Cookie(auth.SessionCookie) != nil {
			t.Fatal("a disabled account got a session cookie")
		}
	}

	f.selfDisable(s.User.ID)

	// A deletion in progress refuses the reactivation and uses the token up.
	signInFor409()
	_, err := f.identity.Deletions().Run(f.ctx, s.User.ID, func(context.Context) (bool, error) {
		f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil).ExpectError(t, 409, "account_deletion_in_progress")
		return true, nil
	})
	testutil.NoError(t, err)

	// A suspension in the meantime is refused.
	signInFor409()
	f.Exec(`update "user" set admin_suspended_at = now() where id = $1`, s.User.ID)
	f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil).ExpectError(t, 403, "account_banned")
	f.selfDisable(s.User.ID)

	// The happy path, then the token is gone.
	signInFor409()
	res = f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil).Expect(t, 200)
	if got := testutil.ReadJSON[identitytest.Session](t, res); got.User.ID != s.User.ID || got.User.Status != "active" {
		t.Fatalf("reactivated session %+v", got)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	if who := identitytest.CurrentSession(t, browser); who == nil || who.User.Status != "active" {
		t.Fatal("not signed in after reactivation")
	}
	f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil).ExpectError(t, 400, "bad_request")
}

// With secure cookies on, every cookie this package writes is Secure.
func TestSecureCookies(t *testing.T) {
	f := newFixtureWith(t, func(pool *pgxpool.Pool) *auth.Sessions {
		return auth.NewSessions(pool, httpx.NewClientIPResolver(nil, logx.Discard()), true)
	})
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	browser := f.NewBrowser()
	res := f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": setupToken}).Expect(t, 200)
	checkSecure(t, res, identity.SetupAccessCookie)
	a := newAuthenticator(t)
	opts := testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "root"}).Expect(t, 200))
	res = f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, a.Register(opts)).Expect(t, 200)
	checkSecure(t, res, auth.SessionCookie, auth.AuthMarkerCookie, auth.AccountReactivationCookie, identity.SetupAccessCookie)
	res = f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	checkSecure(t, res, auth.SessionCookie, auth.OAuthPendingLinkCookie)
}

func TestBearerAuth(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	cookie := testutil.SessionCookie(t, f.Pool, user.ID)

	// Web session tokens cannot be used as Bearer tokens and getSession ignores Bearer.
	webAsBearer := *f.Client
	webAsBearer.Header = http.Header{"Authorization": {"Bearer " + cookie.Value}}
	res := f.call(&webAsBearer, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	if string(res.Body) != "null\n" || len(res.Cookies()) != 0 {
		t.Fatalf("web-as-bearer getSession: %q cookies=%v", res.Body, res.Cookies())
	}
	f.call(&webAsBearer, "getCurrentToken", "GET", "/api/v1/auth/token", nil).Expect(t, 401)

	// Personal API tokens authenticate /auth/token and can self-revoke.
	perms, _ := auth.ParsePermSet([]string{auth.PermClipsRead})
	pat, _, err := f.sessions.CreateAPIToken(f.ctx, user.ID, testutil.WebSession(t, f.Pool, user.ID), "CI script", perms, nil)
	testutil.NoError(t, err)
	asPAT := *f.Client
	asPAT.Header = http.Header{"Authorization": {"Bearer " + pat}}
	var status tokenStatus
	f.call(&asPAT, "getCurrentToken", "GET", "/api/v1/auth/token", nil).Expect(t, 200).JSON(t, &status)
	if status.Kind != auth.ClientKindAPIToken || status.User.ID != user.ID || status.Name == nil || *status.Name != "CI script" || status.ExpiresAt != nil {
		t.Fatalf("pat status = %+v", status)
	}
	f.call(&asPAT, "revokeCurrentToken", "DELETE", "/api/v1/auth/token", nil).Expect(t, 204)
	f.call(&asPAT, "getCurrentToken", "GET", "/api/v1/auth/token", nil).Expect(t, 401)
}

func checkSecure(t *testing.T, res *testutil.Response, names ...string) {
	t.Helper()
	for _, name := range names {
		if c := res.Cookie(name); c == nil || !c.Secure {
			t.Errorf("cookie %s not set Secure: %v", name, res.Header.Values("Set-Cookie"))
		}
	}
}
