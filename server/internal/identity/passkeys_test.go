package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

func TestPasskeyStore(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	handle := webauthn.UserHandle(user.ID)
	c := identitytest.Credential(t)
	c.Counter = 1<<32 - 1
	created, err := f.svc.AddPasskey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID), c, new("  Laptop  "))
	if err != nil || created.Name == nil || *created.Name != "Laptop" || created.DeviceType != "multiDevice" {
		t.Fatalf("add: %+v, %v", created, err)
	}
	_, err = f.svc.AddPasskey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID), identitytest.Credential(t), new(strings.Repeat("n", 65)))
	expectCode(t, "long name", err, "validation_failed")
	// The limit is 64 code points, whatever they take in UTF-16.
	if name, err := NormalizePasskeyName(new(strings.Repeat("😀", 64))); err != nil || *name != strings.Repeat("😀", 64) {
		t.Fatalf("64 emoji: %v", err)
	}
	_, err = NormalizePasskeyName(new(strings.Repeat("😀", 65)))
	expectCode(t, "65 emoji", err, "validation_failed")

	// Store keys as base64url and transports as a comma-separated list.
	var publicKey, transports, aaguid string
	testutil.NoError(t, f.pool.QueryRow(f.ctx, `select public_key, transports, aaguid from user_passkey where id = $1`, created.ID).
		Scan(&publicKey, &transports, &aaguid))
	if publicKey != base64.RawURLEncoding.EncodeToString(c.PublicKey) || transports != "internal,hybrid" || aaguid != c.AAGUID {
		t.Fatalf("stored public_key %q, transports %q, aaguid %q", publicKey, transports, aaguid)
	}

	stored, err := f.svc.FindPasskey(f.ctx, c.CredentialID, handle)
	if err != nil || stored == nil || stored.UserID != user.ID || stored.Counter != int64(c.Counter) || !bytes.Equal(stored.PublicKey, c.PublicKey) ||
		stored.Transports == nil || *stored.Transports != transports {
		t.Fatalf("find: %+v, %v", stored, err)
	}
	if missing, err := f.svc.FindPasskey(f.ctx, "nope", handle); err != nil || missing != nil {
		t.Fatalf("find unknown: %+v, %v", missing, err)
	}
	if recorded, err := f.svc.RecordPasskeyUse(f.ctx, stored.ID, handle, 7); err != nil || !recorded {
		t.Fatalf("record use: %v, %v", recorded, err)
	}
	// Older rows can contain trailing base64url padding.
	testutil.Exec(t, f.pool, `update user_passkey set public_key = public_key || '=' where id = $1`, created.ID)
	stored, err = f.svc.FindPasskey(f.ctx, c.CredentialID, handle)
	testutil.NoError(t, err)
	if stored.Counter != 7 || !bytes.Equal(stored.PublicKey, c.PublicKey) {
		t.Fatalf("padded key after use: %+v", stored)
	}

	// A credential can omit both optional metadata fields.
	bare := identitytest.Credential(t)
	bare.Transports, bare.AAGUID, bare.Counter = nil, "", 3
	if _, err := f.svc.AddPasskey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID), bare, nil); err != nil {
		t.Fatal(err)
	}
	found, err := f.svc.FindPasskey(f.ctx, bare.CredentialID, handle)
	if err != nil || found == nil || !bytes.Equal(found.PublicKey, bare.PublicKey) || found.Transports != nil || found.Counter != 3 {
		t.Fatalf("credential without metadata: %+v, %v", found, err)
	}

	renamed, err := f.svc.RenamePasskey(f.ctx, user.ID, created.ID, new("   "))
	if err != nil || renamed.Name != nil {
		t.Fatalf("rename to blank: %+v, %v", renamed, err)
	}
	other := f.user(testutil.UserOptions{})
	_, err = f.svc.RenamePasskey(f.ctx, other.ID, created.ID, new("x"))
	expectCode(t, "rename someone else's", err, "not_found")

	list, err := f.svc.ListPasskeys(f.ctx, user.ID)
	if err != nil || len(list) != 2 || list[0].ID != created.ID {
		t.Fatalf("list: %+v, %v", list, err)
	}
	all, err := f.svc.PasskeyCredentials(f.ctx, user.ID)
	if err != nil || len(all) != 2 {
		t.Fatalf("credentials: %d, %v", len(all), err)
	}
	testutil.Exec(t, f.pool, `update user_passkey set public_key = 'not base64!' where id = $1`, created.ID)
	if _, err := f.svc.FindPasskey(f.ctx, c.CredentialID, handle); err == nil {
		t.Fatal("accepted a corrupt stored public key")
	}
}

// Cookies cannot carry every byte an operator may put into the token.
func TestSetupTokenSurvivesTheCookie(t *testing.T) {
	pool := testutil.DB(t)
	settings := identitytest.NewSettings(pool)
	settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	for _, token := range []string{
		"0123456789abcdef0123456789abcdef",
		`semicolon; comma, "quotes" and back\slash`,
		"Schlüssel für die Einrichtung 鍵🔑",
		"control \x01 and \x7f, newline \n, tab \t, end",
		"not UTF-8 \xff\xfe, padded to thirty-two bytes",
	} {
		svc := New(Options{
			Pool: pool, Settings: settings, Sessions: testutil.Sessions(pool),
			PublicServerURL: "https://funkbild.example", Production: true, SetupToken: token,
		})
		status, err := svc.VerifySetupToken(token)
		if err != nil || status.TokenRequired {
			t.Fatalf("token %q: %+v, %v", token, status, err)
		}
		rec := httptest.NewRecorder()
		http.SetCookie(rec, svc.SetupAccessCookieFor(true))
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		for _, cookie := range rec.Result().Cookies() {
			r.AddCookie(cookie)
		}
		cookie, err := r.Cookie(SetupAccessCookie)
		if err != nil || !svc.HasSetupAccess(cookie.Value) {
			t.Errorf("token %q: no setup access after the cookie round trip: %v", token, err)
		}
	}
}

func TestPasskeyUserHandle(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	handle, foreign := webauthn.UserHandle(user.ID), webauthn.UserHandle(f.user(testutil.UserOptions{}).ID)
	find := func(c webauthn.Registration, handle string) *StoredPasskey {
		t.Helper()
		p, err := f.svc.FindPasskey(f.ctx, c.CredentialID, handle)
		testutil.NoError(t, err)
		return p
	}
	record := func(p *StoredPasskey, handle string) bool {
		t.Helper()
		ok, err := f.svc.RecordPasskeyUse(f.ctx, p.ID, handle, 1)
		testutil.NoError(t, err)
		return ok
	}

	// A new passkey is tied to the account's handle from the start.
	c := identitytest.Credential(t)
	_, err := f.svc.AddPasskey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID), c, nil)
	testutil.NoError(t, err)
	if find(c, foreign) != nil {
		t.Fatal("found a passkey under another account's handle")
	}
	if p := find(c, handle); p == nil || record(p, foreign) || !record(p, handle) {
		t.Fatalf("the account's own handle: %+v", p)
	}

	// One stored without a handle takes the first that signs in.
	old := identitytest.Credential(t)
	oldKey, err := f.svc.AddPasskey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID), old, nil)
	testutil.NoError(t, err)
	testutil.Exec(t, f.pool, `update user_passkey set user_handle = null where id = $1`, oldKey.ID)
	random := webauthn.UserHandle("c0b7a6c2-0000-4000-8000-000000000000")
	first, second := find(old, random), find(old, foreign)
	if first == nil || second == nil {
		t.Fatal("a passkey without a handle was not found")
	}
	if !record(first, random) || record(second, foreign) {
		t.Fatal("the first handle did not win")
	}
	if find(old, foreign) != nil || find(old, handle) != nil || find(old, random) == nil {
		t.Fatal("the recorded handle is not enforced")
	}
}

func raceSignUps(t *testing.T, ctx context.Context, svc *Service, plan SignUpPlan) {
	t.Helper()
	credentials := []webauthn.Registration{identitytest.Credential(t), identitytest.Credential(t)}
	expectOneWinner(t, "bad_request", func(i int) error {
		p := plan
		if i == 1 {
			p.Username += "2"
		}
		_, err := svc.CreatePasskeyAccount(ctx, p, credentials[i])
		return err
	})
}

func TestPasskeyLinks(t *testing.T) {
	f := newFixture(t)

	invite, err := f.svc.CreateInvite(f.ctx)
	if err != nil || !strings.HasPrefix(invite.URL, "http://localhost:2552/enroll#") {
		t.Fatalf("invite: %+v, %v", invite, err)
	}
	inviteToken := invite.URL[strings.IndexByte(invite.URL, '#')+1:]
	target, err := f.svc.ResolvePasskeyLink(f.ctx, inviteToken)
	if err != nil || target.Username != nil {
		t.Fatalf("resolve invite: %+v, %v", target, err)
	}
	_, err = f.svc.EnrollLink(f.ctx, inviteToken)
	expectCode(t, "enroll with an invite", err, "not_found")

	// An invite admits one sign-up while registrations are closed.
	plan, err := f.svc.PrepareSignUp(f.ctx, " newbie ", inviteToken, false)
	if err != nil || plan.Username != "newbie" || plan.InviteID == "" || plan.FirstAdmin {
		t.Fatalf("plan: %+v, %v", plan, err)
	}
	raceSignUps(t, f.ctx, f.svc, plan)
	_, err = f.svc.ResolvePasskeyLink(f.ctx, inviteToken)
	expectCode(t, "used invite", err, "not_found")
	_, err = f.svc.PrepareSignUp(f.ctx, "late", inviteToken, false)
	expectCode(t, "sign-up with a used invite", err, "not_found")
	_, err = f.svc.PrepareSignUp(f.ctx, "nobody", "", false)
	expectCode(t, "closed sign-up", err, "bad_request")

	// The created account has its passkey under its name.
	name := testutil.Value[string](t, f.pool,
		`select p.name from user_passkey p join "user" u on u.id = p.user_id where u.username in ('newbie', 'newbie2')`,
	)
	if name != "newbie's passkey" && name != "newbie2's passkey" {
		t.Fatalf("passkey name %q", name)
	}

	// An account link replaces the earlier one, works once, and expires.
	user := f.user(testutil.UserOptions{Username: "lost"})
	first, err := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	testutil.NoError(t, err)
	second, err := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	testutil.NoError(t, err)
	firstToken := first.URL[strings.IndexByte(first.URL, '#')+1:]
	secondToken := second.URL[strings.IndexByte(second.URL, '#')+1:]
	_, err = f.svc.ResolvePasskeyLink(f.ctx, firstToken)
	expectCode(t, "replaced link", err, "not_found")
	target, err = f.svc.ResolvePasskeyLink(f.ctx, secondToken)
	if err != nil || target.Username == nil || *target.Username != "lost" {
		t.Fatalf("resolve account link: %+v, %v", target, err)
	}
	_, err = f.svc.PrepareSignUp(f.ctx, "x", secondToken, false)
	expectCode(t, "account link as invite", err, "not_found")

	link, err := f.svc.EnrollLink(f.ctx, secondToken)
	if err != nil || link.User.ID != user.ID {
		t.Fatalf("enroll link: %+v, %v", link, err)
	}
	signIn, err := f.svc.EnrollPasskey(f.ctx, request(), user.ID, link.ID, identitytest.Credential(t))
	if err != nil || signIn.Kind != SignInSession {
		t.Fatalf("enroll: %+v, %v", signIn, err)
	}
	_, err = f.svc.EnrollPasskey(f.ctx, request(), user.ID, link.ID, identitytest.Credential(t))
	expectCode(t, "enroll twice", err, "bad_request")

	third, _ := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	thirdToken := third.URL[strings.IndexByte(third.URL, '#')+1:]
	f.advance(accountLinkTTL + 1)
	_, err = f.svc.ResolvePasskeyLink(f.ctx, thirdToken)
	expectCode(t, "expired link", err, "not_found")
	f.svc.now = timeNow

	_, err = f.svc.CreateAccountPasskeyLink(f.ctx, "00000000-0000-0000-0000-000000000000")
	expectCode(t, "link for unknown user", err, "not_found")
	f.settings.SetPasskeys(false)
	_, err = f.svc.CreateInvite(f.ctx)
	expectCode(t, "invite with passkeys off", err, "passkeys_disabled")
	_, err = f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	expectCode(t, "link with passkeys off", err, "passkeys_disabled")
}

func TestOpenSignUpAndProfile(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OpenRegistrations = true; s.DefaultQuota = new(int64(5 << 30)) })
	f.user(testutil.UserOptions{Username: "Taken"})

	plan, err := f.svc.PrepareSignUp(f.ctx, "taken", "", false)
	testutil.NoError(t, err)
	_, err = f.svc.CreatePasskeyAccount(f.ctx, plan, identitytest.Credential(t))
	expectCode(t, "taken username", err, "username_taken")
	_, err = f.svc.PrepareSignUp(f.ctx, "a/b", "", false)
	expectCode(t, "invalid username", err, "invalid_username")

	plan, _ = f.svc.PrepareSignUp(f.ctx, "fresh", "", false)
	user, err := f.svc.CreatePasskeyAccount(f.ctx, plan, identitytest.Credential(t))
	effectiveQuota, quotaErr := f.svc.EffectiveStorageQuota(f.ctx, user)
	if err != nil || quotaErr != nil || user.IsAdmin() || !user.HasPerm(auth.PermClipsUpload) ||
		user.StorageQuotaMode != "inherit" || effectiveQuota == nil || *effectiveQuota != 5<<30 {
		t.Fatalf("open sign-up: %+v, quota=%v, %v, %v", user, effectiveQuota, err, quotaErr)
	}

	// Profile updates.
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: new("TAKEN")})
	expectCode(t, "rename to taken", err, "username_taken")
	updated, err := f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{
		Username: new(" Fresh "), DisplayName: new("  Fresh Face "), ClipAnnouncementsEnabled: new(false),
	})
	if err != nil || updated.Username != "Fresh" || *updated.DisplayName != "Fresh Face" || updated.ClipAnnouncementsEnabled {
		t.Fatalf("update: %+v, %v", updated, err)
	}
	updated, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{DisplayName: new("")})
	if err != nil || updated.DisplayName != nil {
		t.Fatalf("clear display name: %+v, %v", updated, err)
	}
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{DisplayName: new("a\tb")})
	expectCode(t, "control display name", err, "invalid_display_name")

	// While the provider manages usernames, only resending the current one
	// passes.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.OIDC.ManageUsernames = true })
	f.link(user.ID, "fresh") // label "fresh" is a usable username claim
	authUser, err := f.svc.AuthUser(f.ctx, updated, 0)
	if err != nil || !authUser.OIDCManaged.Username {
		t.Fatalf("oidcManaged: %+v, %v", authUser.OIDCManaged, err)
	}
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: new("renamed")})
	expectCode(t, "managed rename", err, "username_managed")
	if _, err := f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: new("Fresh")}); err != nil {
		t.Fatalf("resend managed username: %v", err)
	}
}

// Setup happens once: of two concurrent first-admin sign-ups one wins, and
// the store records setup as complete.
func TestSetupOnce(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	store, err := config.Load(ctx, pool, testutil.Env(t, "postgres://unused/db", nil), logx.Discard())
	testutil.NoError(t, err)
	svc := New(Options{
		Pool: pool, Settings: store, Sessions: testutil.Sessions(pool),
		PublicServerURL: "https://funkbild.example", Production: true,
	})
	if !svc.SetupRequired() || svc.SetupMode() != SetupModePasskey {
		t.Fatalf("setup state: required %v, mode %q", svc.SetupRequired(), svc.SetupMode())
	}
	status := svc.SetupStatus(false)
	if status.Mode == nil || *status.Mode != SetupModePasskey || !status.TokenRequired {
		t.Fatalf("status: %+v", status)
	}

	_, err = svc.PrepareSignUp(ctx, "root", "", false)
	expectCode(t, "first admin without setup access", err, "forbidden")
	_, err = svc.VerifySetupToken("wrong")
	expectCode(t, "wrong token", err, "bad_request")
	if _, err := svc.VerifySetupToken(" " + svc.setup.value + " "); err != nil {
		t.Fatalf("verify token: %v", err)
	}
	cookie := svc.SetupAccessCookieFor(true)
	if !svc.HasSetupAccess(cookie.Value) || svc.HasSetupAccess("nope") || svc.HasSetupAccess("") {
		t.Fatal("setup access cookie check")
	}
	plan, err := svc.PrepareSignUp(ctx, "root", "", true)
	if err != nil || !plan.FirstAdmin {
		t.Fatalf("plan: %+v, %v", plan, err)
	}

	raceSignUps(t, ctx, svc, plan)
	if svc.SetupRequired() {
		t.Fatal("setup still required")
	}
	admins := testutil.Value[int](t, pool, `select count(*) from user_group ug join permission_group g on g.id = ug.group_id where g.slug = 'admin'`)
	if admins != 1 {
		t.Fatalf("%d admins", admins)
	}
	// Recorded durably: a fresh store reads it back.
	again, err := config.Load(ctx, pool, testutil.Env(t, "postgres://unused/db", nil), logx.Discard())
	if err != nil || !again.SetupComplete() {
		t.Fatalf("reloaded setup state: %v, %v", again.SetupComplete(), err)
	}
	_, err = svc.VerifySetupToken(svc.setup.value)
	expectCode(t, "verify after setup", err, "conflict")
	if err := svc.CheckSignInConfig(ctx); err != nil {
		t.Fatalf("startup check: %v", err)
	}

	if svc.HasSetupAccess(svc.setup.value) {
		t.Error("the token itself passed as an access cookie")
	}

	// A development server on a loopback URL skips the token.
	dev := newSetupToken("", false, "http://localhost:2552")
	if dev.enforced {
		t.Error("loopback development setup enforces the token")
	}
	if !newSetupToken("", true, "http://localhost:2552").enforced || !newSetupToken("x", false, "http://127.0.0.1").enforced {
		t.Error("token not enforced")
	}
}
