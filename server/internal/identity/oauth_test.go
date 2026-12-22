package identity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func profile(sub string, hint *string) OAuthProfile {
	return OAuthProfile{Issuer: identitytest.Issuer, UIDClaim: "sub", ProviderAccountID: sub, UsernameHint: hint, AvatarURL: new("https://idp.example/a.png")}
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
	callback, err := f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID, testutil.WebSession(t, f.pool, existing.ID))
	if err != nil || callback != "http://localhost:2552/clips?x=1" {
		t.Fatalf("link pending: %q, %v", callback, err)
	}
	_, err = f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID, testutil.WebSession(t, f.pool, existing.ID))
	expectCode(t, "link pending twice", err, "bad_request")
	res, err = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-ex", new("existing")))
	if err != nil || res.Kind != OAuthMatched || res.UserID != existing.ID {
		t.Fatalf("sign-in after link: %+v, %v", res, err)
	}

	// An identity linked to one user cannot be linked to another.
	err = f.svc.LinkOAuthAccount(f.ctx, existing.ID, testutil.WebSession(t, f.pool, existing.ID), profile("sub-new", nil))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "already linked") {
		t.Fatalf("link conflict: %v", err)
	}
	// Linking the same identity again to its own user is a refresh.
	if err := f.svc.LinkOAuthAccount(f.ctx, existing.ID, testutil.WebSession(t, f.pool, existing.ID), profile("sub-ex", new("existing"))); err != nil {
		t.Fatalf("relink: %v", err)
	}

	// Sign-up off: an unlinked identity is refused.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.AllowSignUp = false })
	_, err = f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-other", new("zzz")))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "No Funkbild account is linked") {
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
	_, err = f.svc.LinkPendingOAuth(f.ctx, res.PendingToken, existing.ID, testutil.WebSession(t, f.pool, existing.ID))
	expectCode(t, "link with SSO off", err, "oauth_disabled")
}

// A subject names a person only at its issuer, and only as the provider wrote
// it.
func TestOAuthIdentityIsIssuerAndSubject(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
	owner := f.user(testutil.UserOptions{})
	f.link(owner.ID, "1000")
	signIn := func(issuer, subject string) *OAuthSignInResult {
		t.Helper()
		p := profile(subject, nil)
		p.Issuer = issuer
		res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
		testutil.NoError(t, err)
		return res
	}

	if res := signIn(identitytest.Issuer, "1000"); res.Kind != OAuthMatched || res.UserID != owner.ID {
		t.Fatalf("the linked identity: %+v", res)
	}
	seen := map[string]bool{owner.ID: true}
	for _, id := range []struct{ issuer, subject string }{
		{"https://other.example.com", "1000"},
		{identitytest.Issuer + "/", "1000"},
		{identitytest.Issuer, " 1000"},
		{identitytest.Issuer, "1000 "},
	} {
		res := signIn(id.issuer, id.subject)
		if res.Kind != OAuthCreated || seen[res.UserID] {
			t.Fatalf("%q at %q signed in to an existing account: %+v", id.subject, id.issuer, res)
		}
		seen[res.UserID] = true
		if again := signIn(id.issuer, id.subject); again.UserID != res.UserID {
			t.Fatalf("%q at %q came back as %+v", id.subject, id.issuer, again)
		}
	}

	p := profile("1000", nil)
	p.Issuer = ""
	_, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	expectCode(t, "no issuer", err, "bad_request")
}

// setLinkIssuer is the statement docs/oidc.md gives operators for links made
// before issuers were stored.
const setLinkIssuer = `UPDATE auth_account SET issuer = '` + identitytest.Issuer + `' WHERE provider_id = 'oidc' AND issuer IS NULL;`

func TestLinkWithoutIssuer(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.OIDC.AllowSignUp = false })
	user := f.user(testutil.UserOptions{})
	identitytest.LinkFrom(t, f.pool, user.ID, "", "sub-old")

	_, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-old", nil))
	if errCode(err) != "bad_request" || !strings.Contains(err.Error(), "No Funkbild account is linked") {
		t.Fatalf("a link without an issuer signed in: %v", err)
	}
	accounts, err := f.svc.ListLinkedAccounts(f.ctx, user.ID)
	if err != nil || len(accounts) != 1 || accounts[0].Usable {
		t.Fatalf("listed: %+v, %v", accounts, err)
	}

	testutil.Exec(t, f.pool, setLinkIssuer)
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-old", nil))
	if err != nil || res.Kind != OAuthMatched || res.UserID != user.ID {
		t.Fatalf("after setting the issuer: %+v, %v", res, err)
	}
	if accounts, err := f.svc.ListLinkedAccounts(f.ctx, user.ID); err != nil || !accounts[0].Usable {
		t.Fatalf("listed after setting the issuer: %+v, %v", accounts, err)
	}
}

// Only links the configured provider can sign in hand a profile to it.
func TestOIDCManagedFollowsTheProvider(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) {
		s.OIDC.Enabled = true
		s.OIDC.ManageUsernames, s.OIDC.ManageGroups, s.OIDC.ManageQuotas = true, true, true
	})
	linked := f.user(testutil.UserOptions{})
	f.link(linked.ID, "sub-1")
	elsewhere := f.user(testutil.UserOptions{})
	identitytest.LinkFrom(t, f.pool, elsewhere.ID, "https://old.example.com", "sub-2")
	identitytest.LinkFrom(t, f.pool, elsewhere.ID, "", "sub-3")

	managed, err := f.svc.OIDCManaged(f.ctx, linked.ID, elsewhere.ID)
	want := OIDCManagedProfile{Username: true, Groups: true, Quota: true}
	if err != nil || len(managed) != 1 || managed[linked.ID] != want {
		t.Fatalf("managed: %+v, %v", managed, err)
	}
	expectCode(t, "rename a managed user", f.svc.assertUsernameEditable(f.ctx, linked.ID, "renamed"), "username_managed")
	expectCode(t, "rename a user of the old provider", f.svc.assertUsernameEditable(f.ctx, elsewhere.ID, "renamed"), "")

	f.settings.Update(func(s *identitytest.Values) { s.Secret = "" })
	if managed, err := f.svc.OIDCManaged(f.ctx, linked.ID); err != nil || len(managed) != 0 {
		t.Fatalf("managed without a usable provider: %+v, %v", managed, err)
	}
}

func TestOAuthGroupSync(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) {
		s.OIDC.Enabled = true
		s.OIDC.ManageGroups = true
		s.PasskeyEnabled = false
	})

	// The only admin with a method (a linked account) is not demoted by a
	// groups claim; the demotion is skipped and sign-in goes on.
	admin := f.user(testutil.UserOptions{Role: "admin"})
	f.link(admin.ID, "sub-admin")
	p := profile("sub-admin", nil)
	p.Groups = []string{"member"}
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	if err != nil || res.Kind != OAuthMatched || !res.SignIn.Session.User.IsAdmin() {
		t.Fatalf("demotion of last admin: %+v, %v", res, err)
	}

	// A promotion applies, after which the first admin may be demoted.
	user := f.user(testutil.UserOptions{})
	f.link(user.ID, "sub-user")
	p = profile("sub-user", nil)
	p.Groups = []string{"admin"}
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || !res.SignIn.Session.User.IsAdmin() {
		t.Fatalf("promotion: %+v, %v", res, err)
	}
	p = profile("sub-admin", nil)
	p.Groups = []string{"member"}
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || res.SignIn.Session.User.IsAdmin() {
		t.Fatalf("demotion: %+v, %v", res, err)
	}

	// A claim that names no group here leaves the user in the default group,
	// never without one; a provider that sends no claim changes nothing.
	mod := f.user(testutil.UserOptions{Groups: []string{"moderator"}})
	f.link(mod.ID, "sub-mod")
	groupsOf := func(userID string) string {
		return testutil.Value[string](t, f.pool, `
			select coalesce(string_agg(g.slug, ',' order by g.slug), '')
			from user_group ug join permission_group g on g.id = ug.group_id
			where ug.user_id = $1`, userID)
	}
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("sub-mod", nil)); err != nil || groupsOf(mod.ID) != "moderator" {
		t.Fatalf("no groups claim: groups %q, %v", groupsOf(mod.ID), err)
	}
	for _, claim := range [][]string{{"staff", "everyone"}, {}} {
		testutil.Exec(t, f.pool, `delete from user_group where user_id = $1`, mod.ID)
		testutil.Exec(t, f.pool, `insert into user_group (user_id, group_id) select $1, id from permission_group where slug = 'moderator'`, mod.ID)
		p = profile("sub-mod", nil)
		p.Groups = claim
		if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || groupsOf(mod.ID) != "member" {
			t.Fatalf("groups claim %v: groups %q, %v", claim, groupsOf(mod.ID), err)
		}
	}

	// When ManageGroups is off, existing users' groups are left alone.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.ManageGroups = false })
	p = profile("sub-admin", nil)
	p.Groups = []string{"admin"}
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil || res.SignIn.Session.User.IsAdmin() {
		t.Fatalf("unmanaged promotion should not apply: %+v, %v", res, err)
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
	p.Groups = []string{"admin"}
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	if err != nil || res.Kind != OAuthFirstAdmin || res.SignIn.Kind != SignInSession ||
		!res.SignIn.Session.User.IsAdmin() || f.svc.SetupRequired() {
		t.Fatalf("first admin: %+v, %v", res, err)
	}
	if _, err := f.svc.CreateFirstAdminForOAuth(f.ctx, profile("sub-2", nil)); errCode(err) != "bad_request" {
		t.Fatalf("second first admin: %v", err)
	}
}

func TestPendingLinkPayload(t *testing.T) {
	raw, err := json.Marshal(pendingLinkPayload{
		CallbackURL: "https://a.example/x", Profile: &OAuthProfile{
			Issuer: "https://idp.example.com", UIDClaim: "sub", ProviderAccountID: "sub", Groups: []string{"admin"}, StorageQuota: new(storage.LimitQuotaRule(1 << 30)), UsernameHint: new("bob"),
		},
	})
	testutil.NoError(t, err)
	callback, p := pendingLinkFromPayload(raw)
	if callback != "https://a.example/x" || p == nil || p.Issuer != "https://idp.example.com" || p.ProviderAccountID != "sub" || len(p.Groups) != 1 || p.Groups[0] != "admin" ||
		*p.StorageQuota.Bytes != 1<<30 || *p.UsernameHint != "bob" || p.AvatarURL != nil {
		t.Fatalf("pending payload: %q %+v", callback, p)
	}
	for _, bad := range []string{
		`{}`, `[]`, `{"callbackURL":"x"}`,
		`{"profile":{"issuer":"https://idp.example.com","providerAccountId":"s"}}`,
		`{"callbackURL":"x","profile":{"issuer":"https://idp.example.com","providerAccountId":""}}`,
		// An identity without its issuer could be anyone's.
		`{"callbackURL":"x","profile":{"providerAccountId":"s"}}`,
	} {
		if _, p := pendingLinkFromPayload(json.RawMessage(bad)); p != nil {
			t.Errorf("payload %s accepted", bad)
		}
	}
}

func TestOAuthQuotaSyncAndPrecedence(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) {
		s.OIDC.Enabled = true
		s.OIDC.AllowSignUp = true
		s.OIDC.ManageGroups = true
		s.OIDC.ManageQuotas = true
		s.DefaultQuota = new(int64(10 << 30))
	})

	// Configure group quotas: member = 20 GiB, supporter = 100 GiB.
	testutil.Exec(t, f.pool, `update permission_group set storage_quota_mode = 'limit', storage_quota_bytes = $1 where slug = 'member'`, int64(20<<30))
	testutil.Exec(t, f.pool, `insert into permission_group (slug, name, permissions, storage_quota_mode, storage_quota_bytes) values ('supporter', 'Supporter', ARRAY['clips:read']::text[], 'limit', $1)`, int64(100<<30))

	effectiveQuota := func(userID string) *int64 {
		t.Helper()
		var mode string
		var bytes *int64
		testutil.NoError(t, f.pool.QueryRow(f.ctx, `select storage_quota_mode, storage_quota_bytes from "user" where id = $1`, userID).Scan(&mode, &bytes))
		q, err := storage.EffectiveQuota(f.ctx, f.pool, userID, storage.QuotaRule{Mode: mode, Bytes: bytes}, f.svc.DefaultStorageQuotaBytes())
		testutil.NoError(t, err)
		return q
	}

	// 1. Signup with no user quota claim inherits group quota (member = 20 GiB).
	p := profile("sub-q", new("alice"))
	p.Groups = []string{"member"}
	res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p)
	testutil.NoError(t, err)
	if q := effectiveQuota(res.UserID); q == nil || *q != 20<<30 {
		t.Fatalf("signup member quota = %v, want 20 GiB", q)
	}

	// 2. Adding supporter group bumps effective quota to 100 GiB while user claim is absent.
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member", "supporter"}
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q == nil || *q != 100<<30 {
		t.Fatalf("supporter group quota = %v, want 100 GiB", q)
	}

	// 3. Explicit user quota claim overrides group quota (even when different/smaller).
	userLimit := storage.LimitQuotaRule(50 << 30)
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member", "supporter"}
	p.StorageQuota = &userLimit
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q == nil || *q != 50<<30 {
		t.Fatalf("user claim over group = %v, want 50 GiB", q)
	}

	// 4. Invalid user quota claim leaves existing override untouched.
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member", "supporter"}
	p.StorageQuotaInvalid = true
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q == nil || *q != 50<<30 {
		t.Fatalf("invalid claim changed override = %v, want 50 GiB", q)
	}

	// 5. Explicit "unlimited" user claim overrides finite groups.
	unlim := storage.UnlimitedQuotaRule()
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member"}
	p.StorageQuota = &unlim
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q != nil {
		t.Fatalf("unlimited user claim = %d, want nil", *q)
	}

	// 6. Omitting quota claim when ManageQuotas is on resets override to inherit (member = 20 GiB).
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member"}
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q == nil || *q != 20<<30 {
		t.Fatalf("omitted claim reset to group = %v, want 20 GiB", q)
	}

	// 7. When ManageQuotas is off, subsequent logins do not alter the user's quota override.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.ManageQuotas = false })
	p = profile("sub-q", new("alice"))
	p.Groups = []string{"member"}
	p.StorageQuota = &userLimit
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", p); err != nil {
		t.Fatal(err)
	}
	if q := effectiveQuota(res.UserID); q == nil || *q != 20<<30 {
		t.Fatalf("unmanaged quota claim applied = %v, want 20 GiB", q)
	}
}
