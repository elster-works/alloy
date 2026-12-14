package identity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zekurio/alloy/server/internal/identity/identitytest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func profile(sub string, hint *string) OAuthProfile {
	return OAuthProfile{ProviderAccountID: sub, UsernameHint: hint, AvatarURL: new("https://idp.example/a.png")}
}

func TestOAuthFindOrCreate(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })

	// An unknown identity creates an account named after its claim.
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "http://localhost:2552/", profile("sub-new", new("New.Person@corp")))
	if err != nil || res.Kind != OAuthCreated || res.SignIn == nil || res.SignIn.Kind != SignInSession {
		t.Fatalf("first sign-in: %+v, %v", res, err)
	}
	created := res.UserID
	if res.SignIn.Session.User.Username != "new-person" {
		t.Fatalf("username %q", res.SignIn.Session.User.Username)
	}
	if len(f.avatars) != 1 || !strings.HasPrefix(f.avatars[0], created) {
		t.Fatalf("avatar syncs %v", f.avatars)
	}

	// A duplicate sign-up must roll back the user it just created.
	_, err = f.svc.CreateUserForOAuth(f.ctx, profile("sub-new", new("another-user")))
	if errCode(err) != "bad_request" || testutil.Value[int](t, f.pool, `select count(*) from "user"`) != 1 {
		t.Fatalf("duplicate sign-up: %v", err)
	}

	// The same identity signs in to the same account and refreshes its label.
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "http://localhost:2552/", profile("sub-new", new("relabelled")))
	if err != nil || res.Kind != OAuthMatched || res.UserID != created {
		t.Fatalf("second sign-in: %+v, %v", res, err)
	}
	accounts, err := f.svc.ListLinkedAccounts(f.ctx, created)
	if err != nil || len(accounts) != 1 || accounts[0].AccountID != "sub-new" || *accounts[0].AccountLabel != "relabelled" {
		t.Fatalf("linked accounts: %+v, %v", accounts, err)
	}

	// A claim naming an existing user asks that user to link; nothing is
	// created.
	existing := f.user(testutil.UserOptions{Username: "Existing"})
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "http://localhost:2552/clips?x=1", profile("sub-ex", new("existing")))
	if err != nil || res.Kind != OAuthLinkRequired || res.UserID != existing.ID || res.PendingToken == "" || res.SignIn != nil {
		t.Fatalf("matching claim: %+v, %v", res, err)
	}
	pending, err := f.svc.PendingOAuthLink(f.ctx, res.PendingToken)
	if err != nil || pending == nil || *pending.AccountLabel != "existing" {
		t.Fatalf("pending: %+v, %v", pending, err)
	}
	if pending, _ := f.svc.PendingOAuthLink(f.ctx, "nope"); pending != nil {
		t.Fatal("pending for an unknown token")
	}

	// The owner links it; the record is used up.
	callback, err := f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID)
	if err != nil || callback != "http://localhost:2552/clips?x=1" {
		t.Fatalf("link pending: %q, %v", callback, err)
	}
	_, err = f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID)
	expectCode(t, "link pending twice", err, "bad_request")
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-ex", new("existing")))
	if err != nil || res.Kind != OAuthMatched || res.UserID != existing.ID {
		t.Fatalf("sign-in after link: %+v, %v", res, err)
	}

	// An identity linked to one user cannot be linked to another.
	err = f.svc.LinkOAuthAccount(f.ctx, existing.ID, profile("sub-new", nil))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "already linked") {
		t.Fatalf("link conflict: %v", err)
	}
	// Linking the same identity again to its own user is a refresh.
	if err := f.svc.LinkOAuthAccount(f.ctx, existing.ID, profile("sub-ex", new("existing"))); err != nil {
		t.Fatalf("relink: %v", err)
	}

	// Sign-up off: an unlinked identity is refused.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.AllowSignUp = false })
	_, err = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-other", new("zzz")))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "No Alloy account is linked") {
		t.Fatalf("sign-up off: %v", err)
	}

	// A pending sign-up creates a new account instead of linking.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.AllowSignUp = true })
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "http://localhost:2552/", profile("sub-twin", new("Existing")))
	if err != nil || res.Kind != OAuthLinkRequired {
		t.Fatalf("twin: %+v, %v", res, err)
	}
	signIn, callback, err := f.svc.SignUpPendingOAuth(f.ctx, request(), res.PendingToken)
	if err != nil || signIn.Kind != SignInSession || callback != "http://localhost:2552/" ||
		signIn.Session.User.Username != "existing2" {
		t.Fatalf("sign up pending: %+v, %q, %v", signIn, callback, err)
	}
	// Discarding, and SSO turned off meanwhile.
	res, _ = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-third", new("existing")))
	testutil.NoError(t, f.svc.DiscardPendingOAuthLink(f.ctx, res.PendingToken))
	if pending, _ := f.svc.PendingOAuthLink(f.ctx, res.PendingToken); pending != nil {
		t.Fatal("discarded link still pending")
	}
	res, _ = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-fourth", new("existing")))
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	_, err = f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID)
	expectCode(t, "link with SSO off", err, "oauth_disabled")
}

func TestOAuthRoleSync(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.PasskeyEnabled = false })

	// The only admin with a method (a linked account) is not demoted by a
	// role claim; the demotion is skipped and sign-in goes on.
	admin := f.user(testutil.UserOptions{Role: RoleAdmin})
	f.link(admin.ID, "sub-admin")
	p := profile("sub-admin", nil)
	p.Role = new(RoleUser)
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	if err != nil || res.Kind != OAuthMatched || res.SignIn.Session.User.Role != RoleAdmin {
		t.Fatalf("demotion of last admin: %+v, %v", res, err)
	}

	// A promotion applies, after which the first admin may be demoted.
	user := f.user(testutil.UserOptions{})
	f.link(user.ID, "sub-user")
	p = profile("sub-user", nil)
	p.Role = new(RoleAdmin)
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || res.SignIn.Session.User.Role != RoleAdmin {
		t.Fatalf("promotion: %+v, %v", res, err)
	}
	p = profile("sub-admin", nil)
	p.Role = new(RoleUser)
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || res.SignIn.Session.User.Role != RoleUser {
		t.Fatalf("demotion: %+v, %v", res, err)
	}
}

func TestOAuthManagedUsername(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.OIDC.ManageUsernames = true })
	user := f.user(testutil.UserOptions{Username: "old"})
	f.link(user.ID, "sub-1")
	f.user(testutil.UserOptions{Username: "Holder"})

	// A free claim renames; a taken one leaves the name alone.
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-1", new("New Name")))
	if err != nil || res.SignIn.Session.User.Username != "new-name" {
		t.Fatalf("managed rename: %+v, %v", res, err)
	}
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-1", new("holder")))
	if err != nil || res.SignIn.Session.User.Username != "new-name" {
		t.Fatalf("taken managed name: %+v, %v", res, err)
	}
}

func TestOAuthFirstAdmin(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) {
		s.SetupComplete = false
		s.OIDC.Enabled = true
		s.OIDC.AllowSignUp = false
	})

	_, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-1", new("root")))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "marks as an admin") {
		t.Fatalf("non-admin during setup: %v", err)
	}
	p := profile("sub-1", new("root"))
	p.Role = new(RoleAdmin)
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	if err != nil || res.Kind != OAuthFirstAdmin || res.SignIn.Kind != SignInSession ||
		res.SignIn.Session.User.Role != RoleAdmin || f.svc.SetupRequired() {
		t.Fatalf("first admin: %+v, %v", res, err)
	}
	if _, err := f.svc.CreateFirstAdminForOAuth(f.ctx, profile("sub-2", nil)); errCode(err) != "bad_request" {
		t.Fatalf("second first admin: %v", err)
	}
}

func TestPendingLinkPayload(t *testing.T) {
	raw, err := json.Marshal(pendingLinkPayload{
		CallbackURL: "https://a.example/x", Profile: &OAuthProfile{
			ProviderAccountID: "sub", Role: new(RoleAdmin), StorageQuotaBytes: new(int64(1 << 30)), UsernameHint: new("bob"),
		},
	})
	testutil.NoError(t, err)
	callback, p := pendingLinkFromPayload(raw)
	if callback != "https://a.example/x" || p == nil || p.ProviderAccountID != "sub" || *p.Role != RoleAdmin ||
		*p.StorageQuotaBytes != 1<<30 || *p.UsernameHint != "bob" || p.AvatarURL != nil {
		t.Fatalf("pending payload: %q %+v", callback, p)
	}
	for _, bad := range []string{
		`{}`, `{"profile":{"providerAccountId":"s"}}`, `{"callbackURL":"x"}`, `{"callbackURL":"x","profile":{"providerAccountId":""}}`,
		`{"callbackURL":"x","profile":{"providerAccountId":"s","role":"owner"}}`, `[]`,
	} {
		if _, p := pendingLinkFromPayload(json.RawMessage(bad)); p != nil {
			t.Errorf("payload %s accepted", bad)
		}
	}

}
