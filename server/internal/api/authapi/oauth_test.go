package authapi

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const (
	oauthSignIn     = "/api/v1/auth/oauth/sign-in"
	oauthPending    = "/api/v1/auth/oauth/pending"
	oauthLinkSignIn = "/api/v1/auth/oauth/pending/link"
	oauthSignUp     = "/api/v1/auth/oauth/pending/sign-up"
	linkAccount     = "/api/v1/me/accounts/link"
)

func oidcFixture(t *testing.T) (*fixture, *fakeIdP) {
	t.Helper()
	f := newFixture(t)
	idp := newIdP(t)
	f.enableOIDC(idp)
	return f, idp
}

// signIn runs a whole OIDC sign-in from browser as claims and returns the
// callback response and its redirect target.
func (f *fixture) oidcSignIn(idp *fakeIdP, browser *testutil.Client, claims map[string]any, body map[string]any) (*testutil.Response, *url.URL) {
	f.T.Helper()
	if body == nil {
		body = map[string]any{}
	}
	state := f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, body)
	idp.as(claims)
	return callback(f.T, browser, codeQuery(state))
}

func expectRedirect(t *testing.T, loc *url.URL, path string, query map[string]string) {
	t.Helper()
	// The default callback is PUBLIC_SERVER_URL itself, without a path.
	got := loc.Path
	if got == "" {
		got = "/"
	}
	if loc.Scheme+"://"+loc.Host != publicOrigin || got != path {
		t.Fatalf("redirect to %s, want %s%s", loc, publicOrigin, path)
	}
	q := loc.Query()
	for key, want := range query {
		if got := q.Get(key); got != want {
			t.Fatalf("redirect %s: %s=%q, want %q", loc, key, got, want)
		}
	}
	if len(q) != len(query) {
		t.Fatalf("redirect %s: query %v, want only %v", loc, q, query)
	}
}

func TestOAuthFirstSignInAndReturning(t *testing.T) {
	f, idp := oidcFixture(t)
	browser := f.NewBrowser()
	claims := map[string]any{"sub": "sub-1", "preferred_username": "Neo Anderson", "funkbild_groups": "user"}

	res, loc := f.oidcSignIn(idp, browser, claims, map[string]any{"callbackURL": " /clips?tab=new#frag "})
	expectRedirect(t, loc, "/clips", map[string]string{"tab": "new", "welcome": "true"})
	expectCookie(t, res, auth.OAuthStateCookie, oidc.CallbackPath, -1, true)
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	who := identitytest.CurrentSession(t, browser)
	if who == nil || who.User.Username != "neo-anderson" {
		t.Fatalf("signed in as %+v", who)
	}

	// Returning user lands without welcome.
	other := f.NewBrowser()
	_, loc = f.oidcSignIn(idp, other, claims, nil)
	expectRedirect(t, loc, "/", nil)
	if again := identitytest.CurrentSession(t, other); again == nil || again.User.ID != who.User.ID {
		t.Fatalf("returning sign-in as %+v", again)
	}
	if n := f.Count(`select count(*) from "user"`); n != 1 {
		t.Fatalf("%d users after two sign-ins", n)
	}
}

func TestOAuthCallbackFailures(t *testing.T) {
	f, idp := oidcFixture(t)
	claims := map[string]any{"sub": "sub-2", "preferred_username": "trin"}
	fallback := func(loc *url.URL, message string) {
		t.Helper()
		expectRedirect(t, loc, "/login", map[string]string{"oauth_error": message})
	}

	// Missing and unknown state.
	_, loc := callback(t, f.Client, url.Values{"code": {idpCode}})
	fallback(loc, "Missing OAuth state.")
	_, loc = callback(t, f.Client, codeQuery("unknown"))
	fallback(loc, "OAuth sign-in expired. Try again.")

	// The state is single use.
	browser := f.NewBrowser()
	state := f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{})
	idp.as(claims)
	callback(t, browser, codeQuery(state))
	_, loc = callback(t, browser, codeQuery(state))
	fallback(loc, "OAuth sign-in expired. Try again.")

	// An expired state.
	browser = f.NewBrowser()
	state = f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{})
	f.Exec(`update auth_challenge set expires_at = now() - interval '1 second' where identifier = $1`, state)
	_, loc = callback(t, browser, codeQuery(state))
	fallback(loc, "OAuth sign-in expired. Try again.")

	// A state started in another browser: the state cookie is not here.
	browser = f.NewBrowser()
	state = f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{"callbackURL": "/feed"})
	thief := f.NewBrowser()
	res, loc := callback(t, thief, codeQuery(state))
	expectRedirect(t, loc, "/login", map[string]string{"oauth_error": "OAuth sign-in did not start in this browser."})
	if res.Cookie(auth.SessionCookie) != nil {
		t.Fatal("a foreign state signed in")
	}

	// The provider refused.
	browser = f.NewBrowser()
	state = f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{})
	_, loc = callback(t, browser, url.Values{"state": {state}, "error": {"access_denied"}, "error_description": {"nope"}})
	expectRedirect(t, loc, "/login", map[string]string{"oauth_error": "OAuth provider rejected the sign-in: access_denied: nope"})

	// An ID token for another authorization request (nonce mismatch).
	browser = f.NewBrowser()
	state = f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{})
	idp.as(map[string]any{"sub": "sub-2", "nonce": "replayed"})
	_, loc = callback(t, browser, codeQuery(state))
	expectRedirect(t, loc, "/login", map[string]string{"oauth_error": "unexpected JWT claim value encountered"})

	// Sign-up through the provider is off.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.AllowSignUp = false })
	_, loc = f.oidcSignIn(idp, f.NewBrowser(), map[string]any{"sub": "sub-new"}, nil)
	expectRedirect(t, loc, "/login", map[string]string{"oauth_error": "No Funkbild account is linked to this OAuth account. " +
		"Sign in with another method and link it from settings."})
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.AllowSignUp = true })

	// The provider was turned off mid-flow.
	browser = f.NewBrowser()
	state = f.oauthStart(idp, browser, "startOAuthSignIn", oauthSignIn, map[string]any{})
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	res, loc = callback(t, browser, codeQuery(state))
	fallback(loc, "OAuth provider is not enabled.")
	expectCookie(t, res, auth.OAuthStateCookie, oidc.CallbackPath, -1, true)

	// Unknown provider segment.
	f.Client.Get("/api/v1/auth/oauth/callback/github").Expect(t, http.StatusNotFound)
}

// Providers hand out subjects like "1000" independently of each other.
func TestOAuthSubjectOfAnotherIssuer(t *testing.T) {
	f, first := oidcFixture(t)
	claims := map[string]any{"sub": "1000", "preferred_username": "first"}
	browser := f.NewBrowser()
	f.oidcSignIn(first, browser, claims, nil)
	owner := identitytest.CurrentSession(t, browser)
	if owner == nil {
		t.Fatal("first sign-in failed")
	}

	second := newIdP(t)
	f.enableOIDC(second)
	browser = f.NewBrowser()
	f.oidcSignIn(second, browser, map[string]any{"sub": "1000", "preferred_username": "second"}, nil)
	stranger := identitytest.CurrentSession(t, browser)
	if stranger == nil || stranger.User.ID == owner.User.ID {
		t.Fatalf("the same subject of another provider signed in as %+v", stranger)
	}

	// The link works again once its issuer does.
	f.enableOIDC(first)
	browser = f.NewBrowser()
	f.oidcSignIn(first, browser, claims, nil)
	if again := identitytest.CurrentSession(t, browser); again == nil || again.User.ID != owner.User.ID {
		t.Fatalf("back at the first provider: %+v", again)
	}
}

func TestOAuthAccountStates(t *testing.T) {
	f, idp := oidcFixture(t)
	banned := f.user(testutil.UserOptions{Username: "banned"})
	identitytest.LinkFrom(t, f.Pool, banned.ID, idp.srv.URL, "sub-banned")
	f.suspend(banned.ID)
	res, loc := f.oidcSignIn(idp, f.NewBrowser(), map[string]any{"sub": "sub-banned"}, map[string]any{"callbackURL": "/x"})
	expectRedirect(t, loc, "/login", map[string]string{"oauth_error": "This account has been banned by an administrator."})
	if res.Cookie(auth.SessionCookie) != nil {
		t.Fatal("a banned account got a session")
	}

	resting := f.user(testutil.UserOptions{Username: "resting"})
	identitytest.LinkFrom(t, f.Pool, resting.ID, idp.srv.URL, "sub-resting")
	f.selfDisable(resting.ID)
	browser := f.NewBrowser()
	res, loc = f.oidcSignIn(idp, browser, map[string]any{"sub": "sub-resting"}, map[string]any{"callbackURL": "/x?y=1"})
	expectRedirect(t, loc, "/login", map[string]string{"reactivate": "true", "redirect": "/x?y=1"})
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", 600, true)
	f.call(browser, "reactivateAccount", "POST", "/api/v1/auth/reactivate", nil).Expect(t, 200)
}

func TestOAuthSignInEmptyGroups(t *testing.T) {
	f, idp := oidcFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.ManageGroups = true })
	// Another admin can still sign in after Alice loses the admin group.
	for _, name := range []string{"alice", "bob"} {
		user := f.user(testutil.UserOptions{Username: name, Groups: []string{"admin"}})
		identitytest.LinkFrom(t, f.Pool, user.ID, idp.srv.URL, "sub-"+name)
	}

	claims := map[string]any{"sub": "sub-alice"}
	checkGroup := func(want string) {
		t.Helper()
		browser := f.NewBrowser()
		_, loc := f.oidcSignIn(idp, browser, claims, nil)
		expectRedirect(t, loc, "/", nil)
		who := identitytest.CurrentSession(t, browser)
		if who == nil || len(who.User.Groups) != 1 || who.User.Groups[0].Slug != want {
			t.Fatalf("want group %s, got session %+v", want, who)
		}
	}
	checkGroup("admin")
	claims["funkbild_groups"] = []string{}
	checkGroup("member")
}

func TestOAuthPendingLink(t *testing.T) {
	f, idp := oidcFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.ManageGroups = true })
	alice := f.user(testutil.UserOptions{Username: "alice", Groups: []string{"moderator"}})
	claims := map[string]any{"sub": "sub-alice", "preferred_username": "Alice", "funkbild_groups": []string{}}

	// No pending link yet.
	res := f.call(f.Client, "getPendingOAuthLink", "GET", oauthPending, nil).Expect(t, 200)
	if string(res.Body) != "null\n" {
		t.Fatalf("pending link %s", res.Body)
	}

	// The username claim names an existing account: not linked, pending.
	browser := f.NewBrowser()
	res, loc := f.oidcSignIn(idp, browser, claims, map[string]any{"callbackURL": "/settings?a=1"})
	expectRedirect(t, loc, "/login", map[string]string{"link": "true", "redirect": "/settings?a=1"})
	pending := expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", 600, true)
	if res.Cookie(auth.SessionCookie) != nil {
		t.Fatal("a username match signed in")
	}
	var link struct {
		AccountLabel *string `json:"accountLabel"`
	}
	f.call(browser, "getPendingOAuthLink", "GET", oauthPending, nil).Expect(t, 200).JSON(t, &link)
	if link.AccountLabel == nil || *link.AccountLabel != "Alice" {
		t.Fatalf("pending link %+v", link)
	}

	// Alice signs in and links it.
	f.call(browser, "linkPendingOAuth", "POST", oauthLinkSignIn, nil).ExpectError(t, 401, "unauthorized")
	aliceBrowser := f.SignedIn(alice.ID)
	base, _ := url.Parse(aliceBrowser.BaseURL)
	aliceBrowser.HTTP.Jar.SetCookies(base, []*http.Cookie{{Name: pending.Name, Value: pending.Value, Path: pending.Path}})
	res = f.call(aliceBrowser, "linkPendingOAuth", "POST", oauthLinkSignIn, nil).Expect(t, 200)
	expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", -1, true)
	var to struct {
		URL string `json:"url"`
	}
	res.JSON(t, &to)
	if to.URL != publicURL+"/settings?a=1" {
		t.Fatalf("link redirect %q", to.URL)
	}
	if n := f.Count(`select count(*) from auth_account where user_id = $1 and issuer = $2 and provider_account_id = 'sub-alice'`, alice.ID, idp.srv.URL); n != 1 {
		t.Fatal("pending identity not linked")
	}
	// The empty claim must survive storage and apply before the next sign-in.
	if who := identitytest.CurrentSession(t, aliceBrowser); who == nil || len(who.User.Groups) != 1 || who.User.Groups[0].Slug != "member" {
		t.Fatalf("expected default membership after linking, got %+v", who)
	}
	// Used up.
	f.call(aliceBrowser, "linkPendingOAuth", "POST", oauthLinkSignIn, nil).ExpectError(t, 400, "bad_request")
	// The next sign-in with it is a plain sign-in to alice.
	_, loc = f.oidcSignIn(idp, f.NewBrowser(), claims, nil)
	expectRedirect(t, loc, "/", nil)

	// A stale pending cookie is cleared on read.
	stale := f.NewBrowser(&http.Cookie{Name: auth.OAuthPendingLinkCookie, Value: "gone", Path: "/api/v1/auth/oauth/pending"})
	res = f.call(stale, "getPendingOAuthLink", "GET", oauthPending, nil).Expect(t, 200)
	expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", -1, true)
}

func TestOAuthPendingSignUpAndDiscard(t *testing.T) {
	f, idp := oidcFixture(t)
	bob := f.user(testutil.UserOptions{Username: "bob"})
	claims := map[string]any{"sub": "sub-bob2", "preferred_username": "bob", "funkbild_groups": "user"}

	// Discard.
	browser := f.NewBrowser()
	f.oidcSignIn(idp, browser, claims, nil)
	res := f.call(browser, "discardPendingOAuthLink", "DELETE", oauthPending, nil).Expect(t, 204)
	expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", -1, true)
	if n := f.Count(`select count(*) from auth_challenge where purpose = 'oauth-pending-link'`); n != 0 {
		t.Fatalf("%d pending records after discard", n)
	}
	f.call(browser, "discardPendingOAuthLink", "DELETE", oauthPending, nil).Expect(t, 204)

	// Sign up as a new account instead.
	browser = f.NewBrowser()
	res, _ = f.oidcSignIn(idp, browser, claims, map[string]any{"callbackURL": "/home"})
	pending := res.Cookie(auth.OAuthPendingLinkCookie)

	// Refused with any session, keeping the record.
	signedIn := f.SignedIn(bob.ID)
	base, _ := url.Parse(signedIn.BaseURL)
	signedIn.HTTP.Jar.SetCookies(base, []*http.Cookie{{Name: pending.Name, Value: pending.Value, Path: pending.Path}})
	res = f.call(signedIn, "signUpPendingOAuth", "POST", oauthSignUp, nil)
	res.ExpectError(t, 400, "bad_request")
	if res.Cookie(auth.OAuthPendingLinkCookie) != nil {
		t.Fatal("refused sign-up touched the pending cookie")
	}

	res = f.call(browser, "signUpPendingOAuth", "POST", oauthSignUp, nil).Expect(t, 200)
	var to struct {
		URL string `json:"url"`
	}
	res.JSON(t, &to)
	if to.URL != publicURL+"/home?welcome=true" {
		t.Fatalf("sign-up redirect %q", to.URL)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	expectCookie(t, res, auth.OAuthPendingLinkCookie, "/api/v1/auth/oauth/pending", -1, true)
	who := identitytest.CurrentSession(t, browser)
	if who == nil || who.User.ID == bob.ID || who.User.Username == "bob" {
		t.Fatalf("pending sign-up as %+v", who)
	}

	// Without a record.
	f.call(f.NewBrowser(), "signUpPendingOAuth", "POST", oauthSignUp, nil).ExpectError(t, 400, "bad_request")

	// OIDC turned off between callback and link.
	browser = f.NewBrowser()
	res, _ = f.oidcSignIn(idp, browser, map[string]any{"sub": "sub-bob3", "preferred_username": "bob"}, nil)
	pending = res.Cookie(auth.OAuthPendingLinkCookie)
	bobBrowser := f.SignedIn(bob.ID)
	bobBrowser.HTTP.Jar.SetCookies(base, []*http.Cookie{{Name: pending.Name, Value: pending.Value, Path: pending.Path}})
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	f.call(bobBrowser, "linkPendingOAuth", "POST", oauthLinkSignIn, nil).ExpectError(t, 400, "oauth_disabled")
}

func TestOAuthLinkMode(t *testing.T) {
	f, idp := oidcFixture(t)
	user := f.user(testutil.UserOptions{Username: "linker"})
	browser := f.SignedIn(user.ID)

	f.call(f.Client, "linkMyAccount", "POST", linkAccount, map[string]any{}).ExpectError(t, 401, "unauthorized")
	f.call(browser, "linkMyAccount", "POST", linkAccount, map[string]any{"callbackURL": "https://evil.example/"}).ExpectError(t, 400, "untrusted_callback_url")

	state := f.oauthStart(idp, browser, "linkMyAccount", linkAccount, map[string]any{"callbackURL": "/settings/accounts"})
	idp.as(map[string]any{"sub": "sub-link", "preferred_username": "someone-else"})
	_, loc := callback(t, browser, codeQuery(state))
	expectRedirect(t, loc, "/settings/accounts", nil)
	if n := f.Count(`select count(*) from auth_account where user_id = $1 and issuer = $2 and provider_account_id = 'sub-link'`, user.ID, idp.srv.URL); n != 1 {
		t.Fatal("identity not linked")
	}

	// The link must finish in the session that started it.
	state = f.oauthStart(idp, browser, "linkMyAccount", linkAccount, map[string]any{"callbackURL": "/settings/accounts"})
	f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	idp.as(map[string]any{"sub": "sub-link-2"})
	_, loc = callback(t, browser, codeQuery(state))
	expectRedirect(t, loc, "/settings/accounts", map[string]string{"oauth_error": "Sign in again before linking this account."})

	// An identity linked to someone else.
	other := f.user(testutil.UserOptions{})
	browser = f.SignedIn(other.ID)
	state = f.oauthStart(idp, browser, "linkMyAccount", linkAccount, map[string]any{})
	idp.as(map[string]any{"sub": "sub-link"})
	_, loc = callback(t, browser, codeQuery(state))
	expectRedirect(t, loc, "/", map[string]string{"oauth_error": "OAuth account is already linked to another user."})

	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	f.call(browser, "linkMyAccount", "POST", linkAccount, map[string]any{}).ExpectError(t, 400, "oauth_disabled")
}

func TestStartOAuthSignInErrors(t *testing.T) {
	f, idp := oidcFixture(t)
	c := f.Client
	f.call(c, "startOAuthSignIn", "POST", oauthSignIn, nil).ExpectError(t, 400, "validation_failed")
	f.call(c, "startOAuthSignIn", "POST", oauthSignIn, map[string]any{"callbackURL": "http://evil.example/x"}).ExpectError(t, 400, "untrusted_callback_url")
	// A trusted origin is allowed.
	f.call(c, "startOAuthSignIn", "POST", oauthSignIn, map[string]any{"callbackURL": "http://trusted.example/x"}).Expect(t, 200)

	// Discovery fails.
	idp.srv.Close()
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.IssuerURL = idp.srv.URL + "/gone" })
	f.call(c, "startOAuthSignIn", "POST", oauthSignIn, map[string]any{}).ExpectError(t, 400, "bad_request")

	f.settings.Update(func(s *identitytest.Values) { s.Secret = "" })
	f.call(c, "startOAuthSignIn", "POST", oauthSignIn, map[string]any{}).ExpectError(t, 400, "oauth_disabled")
}

func TestOAuthSetupFirstAdmin(t *testing.T) {
	f, idp := oidcFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })

	var status struct {
		Mode        *string `json:"mode"`
		GroupsClaim *string `json:"groupsClaim"`
	}
	f.call(f.Client, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.Mode == nil || *status.Mode != "oidc" || status.GroupsClaim == nil || *status.GroupsClaim != "funkbild_groups" {
		t.Fatalf("setup status %+v", status)
	}

	// Not an admin by the groups claim: back to where setup started.
	_, loc := f.oidcSignIn(idp, f.NewBrowser(), map[string]any{"sub": "u", "funkbild_groups": "user"},
		map[string]any{"callbackURL": "/setup"})
	expectRedirect(t, loc, "/setup", map[string]string{
		"oauth_error": "Only an account your sign-in provider marks as an admin can finish setup.",
	})
	if f.settings.SetupComplete() {
		t.Fatal("setup completed by a non-admin")
	}

	browser := f.NewBrowser()
	res, loc := f.oidcSignIn(idp, browser, map[string]any{"sub": "root", "preferred_username": "root", "funkbild_groups": []any{"member", "admin"}},
		map[string]any{"callbackURL": "/setup"})
	expectRedirect(t, loc, "/setup", nil)
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	if who := identitytest.CurrentSession(t, browser); who == nil || len(who.User.Groups) != 1 || who.User.Groups[0].Slug != "admin" {
		t.Fatalf("first admin %+v", who)
	}
	if !f.settings.SetupComplete() {
		t.Fatal("setup not complete")
	}
}
