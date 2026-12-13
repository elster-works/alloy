package authapi

import (
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/testutil"
	"github.com/zekurio/alloy/server/internal/webauthn"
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
	browser := f.newBrowser()
	a := newAuthenticator(t)

	opts := ceremonyOf(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "  Alice  "}).Expect(t, 200))
	if opts.Options.RP.ID != rpID {
		t.Fatalf("rp id %q", opts.Options.RP.ID)
	}
	// The client posts an id other than the authenticator's; what is stored
	// is the credential id inside the authenticator data.
	res := f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, a.register(opts, b64([]byte("client-chosen-id")))).Expect(t, 200)
	s := sessionOf(t, res)
	if s.User.Username != "Alice" || s.User.Role != "user" {
		t.Fatalf("signed up as %+v", s.User)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	expectCookie(t, res, auth.AuthMarkerCookie, "/", 34560000, false)
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
	var storedID, name string
	if err := f.pool.QueryRow(f.ctx, `select credential_id, name from user_passkey where user_id = $1`, s.User.ID).Scan(&storedID, &name); err != nil {
		t.Fatal(err)
	}
	if storedID != a.id() || name != "Alice's passkey" {
		t.Fatalf("stored credential %q named %q, want %q", storedID, name, a.id())
	}

	// The row this flow wrote is the one a later sign-in finds.
	f.call(browser, "signOut", "DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
	signIn := startSignIn(t, browser)
	res = f.call(browser, "finishPasskeySignIn", "POST", signInVerify, a.assert(t, signIn)).Expect(t, 200)
	if got := sessionOf(t, res); got.User.ID != s.User.ID {
		t.Fatalf("signed in as %q, want %q", got.User.ID, s.User.ID)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	var counter int64
	var lastUsed *string
	if err := f.pool.QueryRow(f.ctx, `select counter, last_used_at::text from user_passkey where user_id = $1`, s.User.ID).Scan(&counter, &lastUsed); err != nil {
		t.Fatal(err)
	}
	if counter != 1 || lastUsed == nil {
		t.Fatalf("counter %d, last used %v", counter, lastUsed)
	}

	// A taken username (case-insensitive) fails at verify.
	other := f.newBrowser()
	opts = ceremonyOf(t, f.call(other, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "alice"}).Expect(t, 200))
	expectCode(t, f.call(other, "finishPasskeySignUp", "POST", signUpVerify, newAuthenticator(t).register(opts, "")), 409, "username_taken")
}

func TestPasskeyChallengeSingleUse(t *testing.T) {
	f := newFixture(t)
	a := newAuthenticator(t)
	f.signUp(f.newBrowser(), a, "single")

	// Two concurrent verifies of one assertion: exactly one wins.
	opts := startSignIn(t, f.browser)
	body := a.assert(t, opts)
	var wg sync.WaitGroup
	results := make([]*testutil.Response, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = f.newBrowser().Do("POST", signInVerify, body)
		}()
	}
	wg.Wait()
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
	browser := f.newBrowser()
	reg := ceremonyOf(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "replay"}).Expect(t, 200))
	b := newAuthenticator(t)
	bad := reg
	bad.Options.Challenge = b64([]byte("not the challenge"))
	expectCode(t, f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, b.register(bad, "")), 400, "passkey_verification_failed")
	expectCode(t, f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, b.register(reg, "")), 400, "passkey_challenge_expired")
}

func TestStartPasskeySignUpErrors(t *testing.T) {
	f := newFixture(t)
	c := f.browser
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{}), 400, "validation_failed")
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "   "}), 400, "validation_failed")
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "x", "invite": " "}), 400, "validation_failed")
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "Search"}), 400, "invalid_username")
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "ok", "invite": "nope"}), 404, "not_found")

	f.settings.set(func(s *fakeSettings) { s.openRegistrations = false })
	expectCode(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "closed"}), 400, "bad_request")

	// During setup only a browser with setup access may sign up.
	f.settings.set(func(s *fakeSettings) { s.setupComplete = false })
	res := f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "admin"})
	expectCode(t, res, 403, "forbidden")
	if errorMessage(res) != identity.SetupAccessRequired {
		t.Fatalf("message %q", errorMessage(res))
	}
}

func TestFinishPasskeySignUpErrors(t *testing.T) {
	f := newFixture(t)
	c := f.newBrowser()
	a := newAuthenticator(t)
	expectCode(t, f.call(c, "finishPasskeySignUp", "POST", signUpVerify, map[string]any{"challengeId": "x"}), 400, "validation_failed")

	unknown := ceremony{ChallengeID: "00000000-0000-4000-8000-000000000000"}
	unknown.Options.Challenge = "abc"
	unknown.Options.RP.ID = rpID
	expectCode(t, f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.register(unknown, "")), 400, "passkey_challenge_expired")

	// Sign-up closed between options and verify.
	opts := ceremonyOf(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "late"}).Expect(t, 200))
	f.settings.set(func(s *fakeSettings) { s.openRegistrations = false })
	expectCode(t, f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.register(opts, "")), 400, "bad_request")
	f.settings.set(func(s *fakeSettings) { s.openRegistrations = true })

	// A challenge from another flow.
	user := f.user(testutil.UserOptions{})
	link, err := f.identity.CreateAccountPasskeyLink(f.ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	enroll := ceremonyOf(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, link.URL)}).Expect(t, 200))
	expectCode(t, f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.register(enroll, "")), 400, "invalid_passkey_registration")

	// A stored username that no longer passes the rules (a challenge written
	// before they changed) fails at account creation.
	wctx := webauthn.Context{Origin: publicOrigin, RPID: rpID}
	bad := "a/b"
	id, err := webauthn.NewChallenges(nil).Insert(f.ctx, f.pool, webauthn.NewChallengeRow{
		Purpose: webauthn.PurposeRegistration, Identifier: bad, Challenge: "c2lnbg",
		Payload: webauthn.RegistrationPayload{Username: &bad, FirstAdmin: new(bool), Context: wctx}, TTL: webauthn.RegistrationTTL,
	})
	if err != nil {
		t.Fatal(err)
	}
	crafted := ceremony{ChallengeID: id}
	crafted.Options.Challenge = "c2lnbg"
	crafted.Options.RP.ID = rpID
	expectCode(t, f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.register(crafted, "")), 400, "invalid_username")
}

func TestPasskeySetupFirstAdmin(t *testing.T) {
	f := newFixture(t)
	f.settings.set(func(s *fakeSettings) { s.setupComplete = false })
	browser := f.newBrowser()

	var status struct {
		Mode          *string `json:"mode"`
		RoleClaim     *string `json:"roleClaim"`
		TokenRequired bool    `json:"tokenRequired"`
	}
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.Mode == nil || *status.Mode != "passkey" || !status.TokenRequired {
		t.Fatalf("setup status %+v", status)
	}
	expectCode(t, f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": " "}), 400, "validation_failed")
	expectCode(t, f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": "wrong"}), 400, "bad_request")
	res := f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": " " + setupToken + " "}).Expect(t, 200)
	expectCookie(t, res, identity.SetupAccessCookie, "/api", 3600, true)
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.TokenRequired {
		t.Fatal("token still required with setup access")
	}

	a := newAuthenticator(t)
	opts := ceremonyOf(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "root"}).Expect(t, 200))
	// The verify needs setup access again.
	expectCode(t, f.call(f.newBrowser(), "finishPasskeySignUp", "POST", signUpVerify, a.register(opts, "")), 403, "forbidden")

	opts = ceremonyOf(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "root"}).Expect(t, 200))
	res = f.call(browser, "finishPasskeySignUp", "POST", signUpVerify, a.register(opts, "")).Expect(t, 200)
	if s := sessionOf(t, res); s.User.Role != "admin" {
		t.Fatalf("first account role %q", s.User.Role)
	}
	expectCookie(t, res, identity.SetupAccessCookie, "/api", -1, true)
	if !f.settings.SetupComplete() {
		t.Fatal("setup not complete")
	}
	f.call(browser, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200).JSON(t, &status)
	if status.Mode != nil {
		t.Fatalf("setup status after setup %+v", status)
	}
	expectCode(t, f.call(browser, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": setupToken}), 409, "conflict")
}

func TestPasskeySignInErrors(t *testing.T) {
	f := newFixture(t)
	c := f.newBrowser()
	a := newAuthenticator(t)
	s := f.signUp(f.newBrowser(), a, "signer")

	expectCode(t, f.call(c, "finishPasskeySignIn", "POST", signInVerify, map[string]any{"challengeId": "x", "response": map[string]any{}}), 400, "validation_failed")
	unknown := ceremony{ChallengeID: "00000000-0000-4000-8000-000000000000"}
	unknown.Options.RPID = rpID
	expectCode(t, f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.assert(t, unknown)), 400, "passkey_challenge_expired")

	// An unknown credential.
	res := f.call(c, "finishPasskeySignIn", "POST", signInVerify, newAuthenticator(t).assert(t, startSignIn(t, c)))
	expectCode(t, res, 400, "bad_request")
	if errorMessage(res) != msgPasskeyNotRegistered {
		t.Fatalf("message %q", errorMessage(res))
	}

	// A signature from another key.
	impostor := newAuthenticator(t)
	impostor.credID = a.credID
	expectCode(t, f.call(c, "finishPasskeySignIn", "POST", signInVerify, impostor.assert(t, startSignIn(t, c))), 400, "passkey_verification_failed")

	// A suspended account never gets a session.
	f.suspend(s.User.ID)
	res = f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.assert(t, startSignIn(t, c)))
	expectCode(t, res, 403, "account_banned")
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", -1, true)
	if cookie(res, auth.SessionCookie) != nil {
		t.Fatal("banned account got a session cookie")
	}

	// Passkeys off.
	opts := startSignIn(t, c)
	f.settings.set(func(s *fakeSettings) { s.passkeyEnabled = false })
	expectCode(t, f.call(c, "startPasskeySignIn", "POST", "/api/v1/auth/passkey/sign-in/options", nil), 400, "passkeys_disabled")
	expectCode(t, f.call(c, "finishPasskeySignIn", "POST", signInVerify, a.assert(t, opts)), 400, "passkeys_disabled")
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
	c := f.newBrowser()

	// Resolve.
	invite, err := f.identity.CreateInvite(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var target struct {
		Username *string `json:"username"`
	}
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": linkToken(t, invite.URL)}).Expect(t, 200).JSON(t, &target)
	if target.Username != nil {
		t.Fatalf("invite target %v", *target.Username)
	}
	expectCode(t, f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": "nope"}), 404, "not_found")
	expectCode(t, f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{}), 400, "validation_failed")

	// An invite signs up while registrations are closed, once.
	f.settings.set(func(s *fakeSettings) { s.openRegistrations = false })
	a := newAuthenticator(t)
	opts := ceremonyOf(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "invited", "invite": linkToken(t, invite.URL)}).Expect(t, 200))
	f.call(c, "finishPasskeySignUp", "POST", signUpVerify, a.register(opts, "")).Expect(t, 200)
	expectCode(t, f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": linkToken(t, invite.URL)}), 404, "not_found")

	// An account link adds a passkey and signs in.
	old := newAuthenticator(t)
	owner := f.signUpWithSettings(old, "owner")
	link, err := f.identity.CreateAccountPasskeyLink(f.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token := linkToken(t, link.URL)
	f.call(c, "resolvePasskeyLink", "POST", linkResolve, map[string]any{"token": token}).Expect(t, 200).JSON(t, &target)
	if target.Username == nil || *target.Username != "owner" {
		t.Fatalf("account link target %v", target.Username)
	}
	expectCode(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, invite.URL)}), 404, "not_found")
	expectCode(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": ""}), 400, "validation_failed")

	browser := f.newBrowser()
	enroll := ceremonyOf(t, f.call(browser, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": token}).Expect(t, 200))
	if len(enroll.Options.ExcludeCredentials) != 1 || enroll.Options.ExcludeCredentials[0].ID != old.id() {
		t.Fatalf("exclude credentials %+v", enroll.Options.ExcludeCredentials)
	}
	// A sign-up challenge is refused here.
	signUp := ceremonyOf(t, f.call(browser, "startPasskeySignUp", "POST", signUpOptions,
		map[string]any{"username": "x", "invite": linkToken(t, mustInvite(t, f))}).Expect(t, 200))
	expectCode(t, f.call(browser, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(signUp, "")), 400, "invalid_passkey_registration")

	fresh := newAuthenticator(t)
	res := f.call(browser, "finishPasskeyEnroll", "POST", enrollVerify, fresh.register(enroll, "")).Expect(t, 200)
	if s := sessionOf(t, res); s.User.ID != owner {
		t.Fatalf("enrolled as %q", s.User.ID)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	if n := f.count(`select count(*) from user_passkey where user_id = $1`, owner); n != 2 {
		t.Fatalf("%d passkeys after enroll", n)
	}
	expectCode(t, f.call(browser, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": token}), 404, "not_found")
	// The new passkey signs in.
	f.call(browser, "finishPasskeySignIn", "POST", signInVerify, fresh.assert(t, startSignIn(t, browser))).Expect(t, 200)
}

func mustInvite(t *testing.T, f *fixture) string {
	t.Helper()
	invite, err := f.identity.CreateInvite(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return invite.URL
}

// signUpWithSettings signs up with registrations opened for the moment.
func (f *fixture) signUpWithSettings(a *authenticator, username string) string {
	f.t.Helper()
	var was bool
	f.settings.set(func(s *fakeSettings) { was, s.openRegistrations = s.openRegistrations, true })
	defer f.settings.set(func(s *fakeSettings) { s.openRegistrations = was })
	return f.signUp(f.newBrowser(), a, username).User.ID
}

func TestPasskeyEnrollErrors(t *testing.T) {
	f := newFixture(t)
	owner := f.signUpWithSettings(newAuthenticator(t), "enrollee")
	start := func(c *testutil.Client) ceremony {
		t.Helper()
		link, err := f.identity.CreateAccountPasskeyLink(f.ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		return ceremonyOf(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": linkToken(t, link.URL)}).Expect(t, 200))
	}
	c := f.newBrowser()
	expectCode(t, f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, map[string]any{}), 400, "validation_failed")
	bad := start(c)
	bad.Options.Challenge = "d3Jvbmc"
	expectCode(t, f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(bad, "")), 400, "passkey_verification_failed")
	expectCode(t, f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(bad, "")), 400, "passkey_challenge_expired")

	// The link is gone by verify.
	opts := start(c)
	f.exec(`delete from auth_challenge where purpose = 'passkey-link'`)
	res := f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(opts, ""))
	expectCode(t, res, 400, "bad_request")
	if errorMessage(res) != identity.PasskeyLinkInvalid {
		t.Fatalf("message %q", errorMessage(res))
	}

	// Self-disabled: the passkey is added, sign-in asks to reactivate.
	opts = start(c)
	f.selfDisable(owner)
	res = f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(opts, ""))
	expectCode(t, res, 409, "account_reactivation_required")
	expectCookie(t, res, auth.AccountReactivationCookie, "/api/v1/auth/reactivate", 600, true)

	// Suspended: refused.
	opts = start(c)
	f.suspend(owner)
	expectCode(t, f.call(c, "finishPasskeyEnroll", "POST", enrollVerify, newAuthenticator(t).register(opts, "")), 403, "account_banned")

	f.settings.set(func(s *fakeSettings) { s.passkeyEnabled = false })
	expectCode(t, f.call(c, "startPasskeyEnroll", "POST", enrollOptions, map[string]any{"token": "anything"}), 400, "passkeys_disabled")
}

func TestPasskeyOriginFromTrustedOrigin(t *testing.T) {
	f := newFixture(t)
	res := f.browser.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil, "Origin", "http://trusted.example")
	opts := ceremonyOf(t, res.Expect(t, 200))
	if opts.Options.RPID != "trusted.example" {
		t.Fatalf("rp id %q for a trusted origin", opts.Options.RPID)
	}
	res = f.browser.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil, "Origin", "http://evil.example")
	if opts := ceremonyOf(t, res.Expect(t, 200)); opts.Options.RPID != rpID {
		t.Fatalf("rp id %q for an untrusted origin", opts.Options.RPID)
	}
}
