package authapi

import (
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const (
	recoveryOptions = "/api/v1/auth/recovery/options"
	recoveryVerify  = "/api/v1/auth/recovery/verify"
)

func TestAccountRecovery(t *testing.T) {
	f := newFixture(t)
	old := newAuthenticator(t)
	userID := f.signUpWithSettings(old, "Recoverer")
	key, err := f.identity.RotateRecoveryKey(f.ctx, userID, testutil.WebSession(t, f.Pool, userID))
	testutil.NoError(t, err)
	stolen := f.SignedIn(userID)
	c := f.NewBrowser()

	// Wrong key, unknown user, malformed key: the same 400.
	for _, body := range []map[string]any{
		{"username": "recoverer", "recoveryKey": strings.Repeat("0", 32)},
		{"username": "nobody", "recoveryKey": key.RecoveryKey},
		{"username": "recoverer", "recoveryKey": "short"},
	} {
		res := f.call(c, "startAccountRecovery", "POST", recoveryOptions, body)
		res.ExpectError(t, 400, "bad_request")
		if res.ErrorMessage(t) != "That username and recovery key do not match." {
			t.Fatalf("message %q", res.ErrorMessage(t))
		}
	}
	f.call(c, "startAccountRecovery", "POST", recoveryOptions, map[string]any{"username": "x"}).ExpectError(t, 400, "validation_failed")

	// Typed loosely: lower case, spaces instead of hyphens, padded username.
	typed := strings.ToLower(strings.ReplaceAll(key.RecoveryKey, "-", " "))
	opts := testutil.ReadCeremony(t, f.call(c, "startAccountRecovery", "POST", recoveryOptions,
		map[string]any{"username": "  RECOVERER ", "recoveryKey": typed}).Expect(t, 200))
	if len(opts.Options.ExcludeCredentials) != 1 || opts.Options.ExcludeCredentials[0].ID != old.ID() {
		t.Fatalf("exclude credentials %+v", opts.Options.ExcludeCredentials)
	}
	// A challenge from another flow is refused at verify.
	signUp := testutil.ReadCeremony(t, f.call(c, "startPasskeySignUp", "POST", signUpOptions, map[string]any{"username": "someone"}).Expect(t, 200))
	f.call(c, "finishAccountRecovery", "POST", recoveryVerify, newAuthenticator(t).Register(signUp)).ExpectError(t, 400, "invalid_passkey_registration")

	fresh := newAuthenticator(t)
	res := f.call(c, "finishAccountRecovery", "POST", recoveryVerify, fresh.Register(opts)).Expect(t, 200)
	var out struct {
		Session     identitytest.Session `json:"session"`
		RecoveryKey struct {
			RecoveryKey string `json:"recoveryKey"`
		} `json:"recoveryKey"`
	}
	res.JSON(t, &out)
	if out.Session.User.ID != userID || out.RecoveryKey.RecoveryKey == "" || out.RecoveryKey.RecoveryKey == key.RecoveryKey {
		t.Fatalf("recovery result %+v", out)
	}
	expectCookie(t, res, auth.SessionCookie, "/", 34560000, true)
	// Every other session ended.
	if who := identitytest.CurrentSession(t, stolen); who != nil {
		t.Fatal("an old session survived recovery")
	}
	// The used key no longer works; the new one does.
	f.call(c, "startAccountRecovery", "POST", recoveryOptions,
		map[string]any{"username": "recoverer", "recoveryKey": key.RecoveryKey}).ExpectError(t, 400, "bad_request")
	opts = testutil.ReadCeremony(t, f.call(c, "startAccountRecovery", "POST", recoveryOptions,
		map[string]any{"username": "recoverer", "recoveryKey": out.RecoveryKey.RecoveryKey}).Expect(t, 200))
	f.call(c, "finishAccountRecovery", "POST", recoveryVerify, map[string]any{"challengeId": opts.ChallengeID}).ExpectError(t, 400, "validation_failed")

	// Verification failure, then the challenge is gone.
	bad := opts
	bad.Options.Challenge = "d3Jvbmc"
	f.call(c, "finishAccountRecovery", "POST", recoveryVerify, newAuthenticator(t).Register(bad)).ExpectError(t, 400, "passkey_verification_failed")
	f.call(c, "finishAccountRecovery", "POST", recoveryVerify, newAuthenticator(t).Register(opts)).ExpectError(t, 400, "passkey_challenge_expired")
}

func TestAccountRecoveryAccountStates(t *testing.T) {
	f := newFixture(t)
	userID := f.signUpWithSettings(newAuthenticator(t), "stateful")
	start := func() testutil.Ceremony {
		t.Helper()
		key, err := f.identity.RotateRecoveryKey(f.ctx, userID, testutil.WebSession(t, f.Pool, userID))
		testutil.NoError(t, err)
		return testutil.ReadCeremony(t, f.call(f.Client, "startAccountRecovery", "POST", recoveryOptions,
			map[string]any{"username": "stateful", "recoveryKey": key.RecoveryKey}).Expect(t, 200))
	}

	// Self-disabled: allowed to start, asked to reactivate at verify, no key.
	f.selfDisable(userID)
	opts := start()
	res := f.call(f.Client, "finishAccountRecovery", "POST", recoveryVerify, newAuthenticator(t).Register(opts))
	res.ExpectError(t, 409, "account_reactivation_required")
	if strings.Contains(string(res.Body), "recoveryKey") {
		t.Fatal("the new key leaked on a refused sign-in")
	}

	// Suspended after start: refused at verify.
	opts = start()
	f.suspend(userID)
	f.call(f.Client, "finishAccountRecovery", "POST", recoveryVerify, newAuthenticator(t).Register(opts)).ExpectError(t, 403, "account_banned")

	// Suspended: refused at start once the key matches.
	key, err := f.identity.RotateRecoveryKey(f.ctx, userID, testutil.WebSession(t, f.Pool, userID))
	testutil.NoError(t, err)
	f.call(f.Client, "startAccountRecovery", "POST", recoveryOptions,
		map[string]any{"username": "stateful", "recoveryKey": key.RecoveryKey}).ExpectError(t, 403, "account_banned")

	f.settings.SetPasskeys(false)
	f.call(f.Client, "startAccountRecovery", "POST", recoveryOptions,
		map[string]any{"username": "stateful", "recoveryKey": key.RecoveryKey}).ExpectError(t, 400, "passkeys_disabled")
}

func TestAccountRecoveryRateLimits(t *testing.T) {
	f := newFixture(t)
	f.user(testutil.UserOptions{Username: "target"})
	try := func(username string) *testutil.Response {
		return f.call(f.Client, "startAccountRecovery", "POST", recoveryOptions,
			map[string]any{"username": username, "recoveryKey": strings.Repeat("0", 32)})
	}
	// Five per username and address, case-insensitively.
	for i := 0; i < 5; i++ {
		try([]string{"target", "TARGET", " Target "}[i%3]).Expect(t, 400)
	}
	res := try("target")
	res.ExpectError(t, 429, "rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// Ten per address over every username.
	for i := 0; i < 4; i++ {
		try("other").Expect(t, 400)
	}
	try("third").ExpectError(t, 429, "rate_limited")
}
