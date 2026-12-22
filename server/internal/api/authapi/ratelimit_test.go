package authapi

import (
	"testing"

	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// The strict bucket (10/min per IP) is shared by exactly the operations that
// start a sign-in or sign-up; the shared bucket (30/min per IP) by the
// other state-changing ones; reads are not limited.
func TestStrictBucket(t *testing.T) {
	f, _ := oidcFixture(t)
	user := f.user(testutil.UserOptions{})
	signedIn := f.SignedIn(user.ID)

	strict := []func() *testutil.Response{
		func() *testutil.Response {
			return f.Client.Do("POST", signUpOptions, map[string]any{"username": "me"})
		},
		func() *testutil.Response { return f.Client.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil) },
		func() *testutil.Response {
			return f.Client.Do("POST", oauthSignIn, map[string]any{"callbackURL": "http://evil.example"})
		},
		func() *testutil.Response { return f.Client.Do("POST", oauthSignUp, nil) },
		func() *testutil.Response {
			return signedIn.Do("POST", linkAccount, map[string]any{"callbackURL": "http://evil.example"})
		},
	}
	for i := 0; i < 10; i++ {
		if res := strict[i%len(strict)](); res.StatusCode == 429 {
			t.Fatalf("request %d limited: %s", i, res.Body)
		}
		// Operations outside the strict bucket do not spend it.
		f.Client.Do("POST", "/api/v1/auth/passkey/link", map[string]any{"token": "x"}).Expect(t, 404)
	}
	ops := []string{"startPasskeySignUp", "startPasskeySignIn", "startOAuthSignIn", "signUpPendingOAuth", "linkMyAccount"}
	for i, call := range strict {
		res := spectest.Check(t, call(), ops[i])
		res.ExpectError(t, 429, "rate_limited")
		f.call(f.Client, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	}
	// The limit applies before the session check.
	f.call(f.Client, "linkMyAccount", "POST", linkAccount, map[string]any{}).ExpectError(t, 429, "rate_limited")
}

func TestSharedBucket(t *testing.T) {
	f := newFixture(t)
	standard := []struct {
		op, method, path string
		body             any
	}{
		{"signOut", "DELETE", "/api/v1/auth/session", nil},
		{"reactivateAccount", "POST", "/api/v1/auth/reactivate", nil},
		{"finishPasskeySignUp", "POST", signUpVerify, map[string]any{}},
		{"finishPasskeySignIn", "POST", signInVerify, map[string]any{}},
		{"resolvePasskeyLink", "POST", linkResolve, map[string]any{}},
		{"startPasskeyEnroll", "POST", enrollOptions, map[string]any{}},
		{"finishPasskeyEnroll", "POST", enrollVerify, map[string]any{}},
		{"startAccountRecovery", "POST", recoveryOptions, map[string]any{}},
		{"finishAccountRecovery", "POST", recoveryVerify, map[string]any{}},
		{"discardPendingOAuthLink", "DELETE", oauthPending, nil},
		{"linkPendingOAuth", "POST", oauthLinkSignIn, nil},
	}
	for i := 0; i < 30; i++ {
		s := standard[i%len(standard)]
		if res := f.Client.Do(s.method, s.path, s.body); res.StatusCode == 429 {
			t.Fatalf("request %d (%s) limited", i, s.op)
		}
	}
	for _, s := range standard {
		f.call(f.Client, s.op, s.method, s.path, s.body).ExpectError(t, 429, "rate_limited")
	}
	// Reads and the strict operations are on other buckets.
	f.call(f.Client, "getSession", "GET", "/api/v1/auth/session", nil).Expect(t, 200)
	f.call(f.Client, "getPendingOAuthLink", "GET", oauthPending, nil).Expect(t, 200)
	f.call(f.Client, "getSetupStatus", "GET", "/api/v1/setup", nil).Expect(t, 200)
	f.call(f.Client, "startPasskeySignIn", "POST", "/api/v1/auth/passkey/sign-in/options", nil).Expect(t, 200)
	f.call(f.Client, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": "x"}).Expect(t, 409)
}

func TestSetupVerifyLimit(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	for i := 0; i < 10; i++ {
		f.Client.Do("POST", "/api/v1/setup/verify", map[string]any{"token": "guess"}).Expect(t, 400)
	}
	f.call(f.Client, "verifySetupToken", "POST", "/api/v1/setup/verify", map[string]any{"token": setupToken}).ExpectError(t, 429, "rate_limited")
}
