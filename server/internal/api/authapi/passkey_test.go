package authapi

import (
	"net/url"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

const (
	signUpOptions = "/api/v1/auth/passkey/sign-up/options"
	signUpVerify  = "/api/v1/auth/passkey/sign-up/verify"
	signInVerify  = "/api/v1/auth/passkey/sign-in/verify"
	enrollOptions = "/api/v1/auth/passkey/enroll/options"
	enrollVerify  = "/api/v1/auth/passkey/enroll/verify"
	linkResolve   = "/api/v1/auth/passkey/link"
)

func TestPasskeySignUpThenSignIn(t *testing.T) {
	f := newFixture(t)
	browser := f.NewBrowser()
	a := newAuthenticator(t)

	opts := testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "  Alice  "}).Expect(t, 200))
	if opts.Options.RP.ID != rpID {
		t.Fatalf("rp id %q", opts.Options.RP.ID)
	}
	// The client posts an id other than the authenticator's; what is stored
	// is the credential id inside the authenticator data.
	registration := a.Register(opts)
	response := registration["response"].(map[string]any)
	postedID := b64([]byte("client-chosen-id"))
	response["id"], response["rawId"] = postedID, postedID
	res := f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, registration).Expect(t, 200)
	s := testutil.ReadJSON[identitytest.Session](t, res)
	if s.User.Username != "Alice" || len(s.User.Groups) != 1 || s.User.Groups[0].Slug != "member" {
		t.Fatalf("signed up as %+v", s.User)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	expectCookie(t, res, auth.AuthMarkerCookie, "/", 34560000, false)
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
	var storedID, name string
	testutil.NoError(t, f.Pool.QueryRow(f.ctx, `select credential_id, name from user_passkey where user_id = $1`, s.User.ID).Scan(&storedID, &name))
	if storedID != a.ID() || name != "Alice's passkey" {
		t.Fatalf("stored credential %q named %q, want %q", storedID, name, a.ID())
	}

	// The row this flow wrote is the one a later sign-in finds.
	f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	signIn := identitytest.StartSignIn(t, browser)
	res = f.call(browser, "finishPasskeySignIn", "POST", signInVerify, a.Assert(t, signIn)).Expect(t, 200)
	if got := testutil.ReadJSON[identitytest.Session](t, res); got.User.ID != s.User.ID {
		t.Fatalf("signed in as %q, want %q", got.User.ID, s.User.ID)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	var counter int64
	var lastUsed *string
	testutil.NoError(t, f.Pool.QueryRow(f.ctx, `select counter, last_used_at::text from user_passkey where user_id = $1`, s.User.ID).Scan(&counter, &lastUsed))
	if counter != 1 || lastUsed == nil {
		t.Fatalf("counter %d, last used %v", counter, lastUsed)
	}

	// A taken username (case-insensitive) fails at verify.
	other := f.NewBrowser()
	opts = testutil.ReadCeremony(t, f.call(other, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "alice"}).Expect(t, 200))
	f.call(other, "finishPasskeySignUp", "POST", signUpVerify, newAuthenticator(t).Register(opts)).ExpectError(t, 409, "username_taken")
}

func TestPasskeyChallengeSingleUse(t *testing.T) {
	f := newFixture(t)
	a := newAuthenticator(t)
	f.signUp(f.NewBrowser(), a, "single")

	// Two concurrent verifies of one assertion: exactly one wins.
	opts := identitytest.StartSignIn(t, f.Client)
	body := a.Assert(t, opts)
	results := testutil.ConcurrentRequests(t, 2, func(int) (*testutil.Response, error) {
		return f.NewBrowser().Request("POST", signInVerify, body)
	})
	ok, expired := 0, 0
	for _, res := range results {
		switch {
		case res.StatusCode == 200:
			ok++
		case res.StatusCode == 400 && res.ErrorCode() == "passkey_challenge_expired":
			expired++
		default:
			t.Fatalf("concurrent verify: %d %s", res.StatusCode, res.Body)
		}
	}
	if ok != 1 || expired != 1 {
		t.Fatalf("%d won, %d expired; want 1 and 1", ok, expired)
	}

	// Registration challenges too, and a failed verify uses the challenge up.
	browser := f.NewBrowser()
	reg := testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "replay"}).Expect(t, 200))
	b := newAuthenticator(t)
	bad := reg
	bad.Options.Challenge = b64([]byte("not the challenge"))
	f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, b.Register(bad)).ExpectError(t, 400, "passkey_verification_failed")
	f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, b.Register(reg)).ExpectError(t, 400, "passkey_challenge_expired")
}

func TestStartPasskeySignUpErrors(t *testing.T) {
	f := newFixture(t)
	c := f.Client
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{}).ExpectError(t, 400, "validation_failed")
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "   "}).ExpectError(t, 400, "validation_failed")
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "x", "invite": " "}).ExpectError(t, 400, "validation_failed")
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "Search"}).ExpectError(t, 400, "invalid_username")
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "ok", "invite": "nope"}).ExpectError(t, 404, "not_found")

	f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = false })
	f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "closed"}).ExpectError(t, 400, "bad_request")

	// During setup only a browser with setup access may sign up.
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	res := f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "admin"})
	res.ExpectError(t, 403, "forbidden")
	if res.ErrorMessage(t) != identity.SetupAccessRequired {
		t.Fatalf("message %q", res.ErrorMessage(t))
	}
}

func TestFinishPasskeySignUpErrors(t *testing.T) {
	f := newFixture(t)
	c := f.NewBrowser()
	a := newAuthenticator(t)
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, map[string]any{"challengeId": "x"}).ExpectError(t, 400, "validation_failed")

	unknown := testutil.Ceremony{ChallengeID: "00000000-0000-4000-8000-000000000000"}
	unknown.Options.Challenge = "abc"
	unknown.Options.RP.ID = rpID
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.Register(unknown)).ExpectError(t, 400, "passkey_challenge_expired")

	// Sign-up closed between options and verify.
	opts := testutil.ReadCeremony(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "late"}).Expect(t, 200))
	f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = false })
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.Register(opts)).ExpectError(t, 400, "bad_request")
	f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = true })

	// A challenge from another flow.
	user := f.user(testutil.UserOptions{})
	link, err := f.identity.CreateAccountPasskeyLink(f.ctx, user.ID)
	testutil.NoError(t, err)
	enroll := testutil.ReadCeremony(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, link.URL)}).Expect(t, 200))
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.Register(enroll)).ExpectError(t, 400, "invalid_passkey_registration")

	// A stored username that no longer passes the rules (a challenge written
	// before they changed) fails at account creation.
	wctx := webauthn.Context{Origin: publicOrigin, RPID: rpID}
	craft := func(payload webauthn.RegistrationPayload) testutil.Ceremony {
		t.Helper()
		payload.FirstAdmin, payload.Context = new(bool), wctx
		id, err := webauthn.NewChallenges(nil).Insert(f.ctx, f.Pool, webauthn.NewChallengeRow{
			Purpose: webauthn.PurposeRegistration, Identifier: "crafted", Challenge: "c2lnbg",
			Payload: payload, TTL: webauthn.RegistrationTTL,
		})
		testutil.NoError(t, err)
		crafted := testutil.Ceremony{ChallengeID: id}
		crafted.Options.Challenge = "c2lnbg"
		crafted.Options.RP.ID = rpID
		return crafted
	}
	bad, good, accountID := "a/b", "crafted", httpx.NewUUID()
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify,
		a.Register(craft(webauthn.RegistrationPayload{AccountID: &accountID, Username: &bad}))).ExpectError(t, 400, "invalid_username")

	// The account's id comes from the challenge, never from the request.
	for _, id := range []*string{nil, &bad} {
		body := a.Register(craft(webauthn.RegistrationPayload{AccountID: id, Username: &good}))
		body["accountId"] = accountID
		f.call(c, "finishPasskeySignUp", "POST", signUpVerify, body).ExpectError(t, 400, "invalid_passkey_registration")
	}
}

// Every passkey of an account carries the account's id as its user handle,
// and signs in only with it.
func TestPasskeyUserHandle(t *testing.T) {
	f := newFixture(t)
	c := f.NewBrowser()
	first := newAuthenticator(t)
	user := f.signUp(f.NewBrowser(), first, "handled").User
	handle := b64([]byte(user.ID))
	link, err := f.identity.CreateAccountPasskeyLink(f.ctx, user.ID)
	testutil.NoError(t, err)
	second := newAuthenticator(t)
	enroll := testutil.ReadCeremony(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, link.URL)}).Expect(t, 200))
	f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, second.Register(enroll)).Expect(t, 200)
	if first.UserHandle != handle || second.UserHandle != handle {
		t.Fatalf("user handles %q and %q, want %q", first.UserHandle, second.UserHandle, handle)
	}

	signIn := func(a *testutil.Authenticator, handle string) *testutil.Response {
		t.Helper()
		a.UserHandle = handle
		return f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.Assert(t, identitytest.StartSignIn(t, c)))
	}
	foreign := b64([]byte(httpx.NewUUID()))
	signIn(second, foreign).ExpectError(t, 400, "bad_request")
	signIn(second, handle).Expect(t, 200)

	body := second.Assert(t, identitytest.StartSignIn(t, c))
	inner := body["response"].(map[string]any)["response"].(map[string]any)
	delete(inner, "userHandle")
	f.call(c, "finishPasskeySignIn", "POST", signInVerify, body).ExpectError(t, 400, "validation_failed")
	for _, malformed := range []any{nil, "", 7, "not base64url!", b64(make([]byte, 65))} {
		inner["userHandle"] = malformed
		f.call(c, "finishPasskeySignIn", "POST", signInVerify, body).ExpectError(t, 400, "validation_failed")
	}

	// A passkey from before handles were stored gets its handle from the
	// first sign-in that verifies, and is held to it afterwards.
	f.Exec(`update user_passkey set user_handle = null where credential_id = $1`, first.ID())
	stored := func() *string {
		return testutil.Value[*string](t, f.Pool, `select user_handle from user_passkey where credential_id = $1`, first.ID())
	}
	impostor := newAuthenticator(t)
	impostor.CredentialID = first.CredentialID
	signIn(impostor, foreign).ExpectError(t, 400, "passkey_verification_failed")
	if got := stored(); got != nil {
		t.Fatalf("an unverified sign-in recorded the handle %q", *got)
	}
	random := b64([]byte(httpx.NewUUID()))
	signIn(first, random+"=").Expect(t, 200) // the padding browsers leave out
	if got := stored(); got == nil || *got != random {
		t.Fatalf("recorded handle %v, want %q", got, random)
	}
	signIn(first, handle).ExpectError(t, 400, "bad_request")
	signIn(first, random).Expect(t, 200)
}

func TestPasskeySetupFirstAdmin(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	browser := f.NewBrowser()

	var status struct {
		Mode          *string `json:"mode"`
		GroupsClaim   *string `json:"groupsClaim"`
		TokenRequired bool    `json:"tokenRequired"`
	}
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.Mode == nil || *status.Mode != "passkey" || status.GroupsClaim != nil || !status.TokenRequired {
		t.Fatalf("setup status %+v", status)
	}
	f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": " "}).ExpectError(t, 400, "validation_failed")
	f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": "wrong"}).ExpectError(t, 400, "bad_request")
	res := f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": " " + setupToken + " "}).Expect(t, 200)
	expectCookie(t, res, identity.SetupAccessCookie, "/api", 3600, true)
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.TokenRequired {
		t.Fatal("token still required with setup access")
	}

	a := newAuthenticator(t)
	opts := testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "root"}).Expect(t, 200))
	// The verify needs setup access again.
	f.call(f.NewBrowser(), "finishPasskeySignUp", "POST", signUpVerify, a.Register(opts)).ExpectError(t, 403, "forbidden")

	opts = testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "root"}).Expect(t, 200))
	res = f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, a.Register(opts)).Expect(t, 200)
	if s := testutil.ReadJSON[identitytest.Session](t, res); len(s.User.Groups) != 1 || s.User.Groups[0].Slug != "admin" {
		t.Fatalf("first account groups %+v", s.User.Groups)
	}
	expectCookie(t, res, identity.SetupAccessCookie, "/api", -1, true)
	if !f.settings.SetupComplete() {
		t.Fatal("setup not complete")
	}
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.Mode != nil {
		t.Fatalf("setup status after setup %+v", status)
	}
	f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": setupToken}).ExpectError(t, 409, "conflict")
}

func TestPasskeySignInErrors(t *testing.T) {
	f := newFixture(t)
	c := f.NewBrowser()
	a := newAuthenticator(t)
	s := f.signUp(f.NewBrowser(), a, "signer")

	f.call(c, "finishPasskeySignIn", "POST", signInVerify, map[string]any{"challengeId": "x", "response": map[string]any{}}).ExpectError(t, 400, "validation_failed")
	unknown := testutil.Ceremony{ChallengeID: "00000000-0000-4000-8000-000000000000"}
	unknown.Options.RPID = rpID
	f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.Assert(t, unknown)).ExpectError(t, 400, "passkey_challenge_expired")

	// An unknown credential.
	stranger := newAuthenticator(t)
	stranger.UserHandle = a.UserHandle
	res := f.call(c, "finishPasskeySignIn", "POST", signInVerify, stranger.Assert(t, identitytest.StartSignIn(t, c)))
	res.ExpectError(t, 400, "bad_request")
	if res.ErrorMessage(t) != msgPasskeyNotRegistered {
		t.Fatalf("message %q", res.ErrorMessage(t))
	}

	// A signature from another key.
	impostor := newAuthenticator(t)
	impostor.CredentialID, impostor.UserHandle = a.CredentialID, a.UserHandle
	f.call(c, "finishPasskeySignIn", "POST", signInVerify, impostor.Assert(t, identitytest.StartSignIn(t, c))).ExpectError(t, 400, "passkey_verification_failed")

	// A suspended account never gets a session.
	f.suspend(s.User.ID)
	res = f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.Assert(t, identitytest.StartSignIn(t, c)))
	res.ExpectError(t, 403, "account_banned")
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
	if res.Cookie(auth.SessionCookie) != nil {
		t.Fatal("banned account got a session cookie")
	}

	// Passkeys off.
	opts := identitytest.StartSignIn(t, c)
	f.settings.SetPasskeys(false)
	f.call(c, "startPasskeySignIn", "POST", "/api/v1/auth/passkey/sign-in/options", nil).ExpectError(t, 400, "passkeys_disabled")
	f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.Assert(t, opts)).ExpectError(t, 400, "passkeys_disabled")
}

// linkToken is the token in a passkey link's fragment.
func linkToken(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil || u.Fragment == "" || !strings.HasSuffix(u.Path, "/enroll") {
		t.Fatalf("passkey link %q", raw)
	}
	return u.Fragment
}

func TestPasskeyLinks(t *testing.T) {
	f := newFixture(t)
	c := f.NewBrowser()

	// Resolve.
	invite, err := f.identity.CreateInvite(f.ctx)
	testutil.NoError(t, err)
	var target struct {
		Username *string `json:"username"`
	}
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": linkToken(t, invite.URL)}).Expect(t, 200).JSON(t, &target)
	if target.Username != nil {
		t.Fatalf("invite target %v", *target.Username)
	}
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": "nope"}).ExpectError(t, 404, "not_found")
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{}).ExpectError(t, 400, "validation_failed")

	// An invite signs up while registrations are closed, once.
	f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = false })
	a := newAuthenticator(t)
	opts := testutil.ReadCeremony(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "invited", "invite": linkToken(t, invite.URL)}).Expect(t, 200))
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.Register(opts)).Expect(t, 200)
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": linkToken(t, invite.URL)}).ExpectError(t, 404, "not_found")

	// An account link adds a passkey and signs in.
	old := newAuthenticator(t)
	owner := f.signUpWithSettings(old, "owner")
	link, err := f.identity.CreateAccountPasskeyLink(f.ctx, owner)
	testutil.NoError(t, err)
	token := linkToken(t, link.URL)
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": token}).Expect(t, 200).JSON(t, &target)
	if target.Username == nil || *target.Username != "owner" {
		t.Fatalf("account link target %v", target.Username)
	}
	f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, invite.URL)}).ExpectError(t, 404, "not_found")
	f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": ""}).ExpectError(t, 400, "validation_failed")

	browser := f.NewBrowser()
	enroll := testutil.ReadCeremony(t, f.call(browser, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": token}).Expect(t, 200))
	if len(enroll.Options.ExcludeCredentials) != 1 || enroll.Options.ExcludeCredentials[0].ID != old.ID() {
		t.Fatalf("exclude credentials %+v", enroll.Options.ExcludeCredentials)
	}
	// A sign-up challenge is refused here.
	signUp := testutil.ReadCeremony(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "x", "invite": linkToken(t, mustInvite(t, f))}).Expect(t, 200))
	f.call(browser, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(signUp)).ExpectError(t, 400, "invalid_passkey_registration")

	fresh := newAuthenticator(t)
	res := f.call(browser, "finishPasskeyEnroll", "POST", enrollVerify, fresh.Register(enroll)).Expect(t, 200)
	if s := testutil.ReadJSON[identitytest.Session](t, res); s.User.ID != owner {
		t.Fatalf("enrolled as %q", s.User.ID)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	if n := f.Count(`select count(*) from user_passkey where user_id = $1`, owner); n != 2 {
		t.Fatalf("%d passkeys after enroll", n)
	}
	f.call(browser, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": token}).ExpectError(t, 404, "not_found")
	// The new passkey signs in.
	f.call(browser, "finishPasskeySignIn", "POST", signInVerify, fresh.Assert(t, identitytest.StartSignIn(t, browser))).Expect(t, 200)
}

func mustInvite(t *testing.T, f *fixture) string {
	t.Helper()
	invite, err := f.identity.CreateInvite(f.ctx)
	testutil.NoError(t, err)
	return invite.URL
}

// signUpWithSettings signs up with registrations opened for the moment.
func (f *fixture) signUpWithSettings(a *testutil.Authenticator, username string) string {
	f.T.Helper()
	var was bool
	f.settings.Update(func(s *identitytest.Values) { was, s.OpenRegistrations = s.OpenRegistrations, true })
	defer f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = was })
	return f.signUp(f.NewBrowser(), a, username).User.ID
}

func TestPasskeyEnrollErrors(t *testing.T) {
	f := newFixture(t)
	owner := f.signUpWithSettings(newAuthenticator(t), "enrollee")
	start := func(c *testutil.Client) testutil.Ceremony {
		t.Helper()
		link, err := f.identity.CreateAccountPasskeyLink(f.ctx, owner)
		testutil.NoError(t, err)
		return testutil.ReadCeremony(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, link.URL)}).Expect(t, 200))
	}
	c := f.NewBrowser()
	f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, map[string]any{}).ExpectError(t, 400, "validation_failed")
	bad := start(c)
	bad.Options.Challenge = "d3Jvbmc"
	f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(bad)).ExpectError(t, 400, "passkey_verification_failed")
	f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(bad)).ExpectError(t, 400, "passkey_challenge_expired")

	// The link is gone by verify.
	opts := start(c)
	f.Exec(`delete from auth_challenge where purpose = 'passkey-link'`)
	res := f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(opts))
	res.ExpectError(t, 400, "bad_request")
	if res.ErrorMessage(t) != identity.PasskeyLinkInvalid {
		t.Fatalf("message %q", res.ErrorMessage(t))
	}

	// Self-disabled: the passkey is added, sign-in asks to reactivate.
	opts = start(c)
	f.selfDisable(owner)
	res = f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(opts))
	res.ExpectError(t, 409, "account_reactivation_required")
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", 600, true)

	// Suspended: refused.
	opts = start(c)
	f.suspend(owner)
	f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).Register(opts)).ExpectError(t, 403, "account_banned")

	f.settings.SetPasskeys(false)
	f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": "anything"}).ExpectError(t, 400, "passkeys_disabled")
}

func TestPasskeyOriginFromTrustedOrigin(t *testing.T) {
	f := newFixture(t)
	res := f.Client.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil, "Origin", "http://trusted.example")
	opts := testutil.ReadCeremony(t, res.Expect(t, 200))
	if opts.Options.RPID != "trusted.example" {
		t.Fatalf("rp id %q for a trusted origin", opts.Options.RPID)
	}
	res = f.Client.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil, "Origin", "http://evil.example")
	if opts := testutil.ReadCeremony(t, res.Expect(t, 200)); opts.Options.RPID != rpID {
		t.Fatalf("rp id %q for an untrusted origin", opts.Options.RPID)
	}
}
