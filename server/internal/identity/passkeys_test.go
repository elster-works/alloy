package identity

import (
	"bytes"
	"encoding/base64"
	"strings"
	"sync"
	"testing"

	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestPasskeyStore(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	c := credential()
	created, err := f.svc.AddPasskey(f.ctx, user.ID, c, ptr("  Laptop  "))
	if err != nil || created.Name == nil || *created.Name != "Laptop" || created.DeviceType != "multiDevice" {
		t.Fatalf("add: %+v, %v", created, err)
	}
	_, err = f.svc.AddPasskey(f.ctx, user.ID, credential(), ptr(strings.Repeat("n", 65)))
	expectCode(t, "long name", err, "validation_failed")

	// Store keys as base64url and transports as a comma-separated list.
	var publicKey, transports string
	f.pool.QueryRow(f.ctx, `select public_key, transports from user_passkey where id = $1`, created.ID).
		Scan(&publicKey, &transports)
	if publicKey != base64.RawURLEncoding.EncodeToString(c.PublicKey) || transports != "internal,hybrid" {
		t.Fatalf("stored public_key %q, transports %q", publicKey, transports)
	}

	stored, err := f.svc.FindPasskeyByCredentialID(f.ctx, c.CredentialID)
	if err != nil || stored == nil || stored.UserID != user.ID || !bytes.Equal(stored.PublicKey, c.PublicKey) ||
		len(stored.Transports) != 2 || stored.AAGUID == nil {
		t.Fatalf("find: %+v, %v", stored, err)
	}
	if missing, err := f.svc.FindPasskeyByCredentialID(f.ctx, "nope"); err != nil || missing != nil {
		t.Fatalf("find unknown: %+v, %v", missing, err)
	}
	if err := f.svc.RecordPasskeyUse(f.ctx, stored.ID, 7); err != nil {
		t.Fatal(err)
	}
	stored, _ = f.svc.FindPasskeyByCredentialID(f.ctx, c.CredentialID)
	if stored.Counter != 7 {
		t.Fatalf("counter %d after use", stored.Counter)
	}

	// A credential can omit both optional metadata fields.
	bare := credential()
	bare.Transports, bare.AAGUID, bare.Counter = nil, "", 3
	if _, err := f.svc.AddPasskey(f.ctx, user.ID, bare, nil); err != nil {
		t.Fatal(err)
	}
	found, err := f.svc.FindPasskeyByCredentialID(f.ctx, bare.CredentialID)
	if err != nil || found == nil || !bytes.Equal(found.PublicKey, bare.PublicKey) || found.Transports != nil || found.Counter != 3 {
		t.Fatalf("credential without metadata: %+v, %v", found, err)
	}

	renamed, err := f.svc.RenamePasskey(f.ctx, user.ID, created.ID, ptr("   "))
	if err != nil || renamed.Name != nil {
		t.Fatalf("rename to blank: %+v, %v", renamed, err)
	}
	other := f.user(testutil.UserOptions{})
	_, err = f.svc.RenamePasskey(f.ctx, other.ID, created.ID, ptr("x"))
	expectCode(t, "rename someone else's", err, "not_found")

	list, err := f.svc.ListPasskeys(f.ctx, user.ID)
	if err != nil || len(list) != 2 || list[0].ID != created.ID {
		t.Fatalf("list: %+v, %v", list, err)
	}
	all, err := f.svc.PasskeyCredentials(f.ctx, user.ID)
	if err != nil || len(all) != 2 {
		t.Fatalf("credentials: %d, %v", len(all), err)
	}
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
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := plan
			p.Username = []string{"newbie", "newbie2"}[i]
			_, errs[i] = f.svc.CreatePasskeyAccount(f.ctx, p, credential())
		}(i)
	}
	wg.Wait()
	codes := map[string]int{}
	for _, err := range errs {
		codes[errCode(err)]++
	}
	if codes[""] != 1 || codes["bad_request"] != 1 {
		t.Fatalf("two sign-ups on one invite: %v", codes)
	}
	_, err = f.svc.ResolvePasskeyLink(f.ctx, inviteToken)
	expectCode(t, "used invite", err, "not_found")
	_, err = f.svc.PrepareSignUp(f.ctx, "late", inviteToken, false)
	expectCode(t, "sign-up with a used invite", err, "not_found")
	_, err = f.svc.PrepareSignUp(f.ctx, "nobody", "", false)
	expectCode(t, "closed sign-up", err, "bad_request")

	// The created account has its passkey under its name.
	var name string
	f.pool.QueryRow(f.ctx,
		`select p.name from user_passkey p join "user" u on u.id = p.user_id where u.username in ('newbie', 'newbie2')`,
	).Scan(&name)
	if name != "newbie's passkey" && name != "newbie2's passkey" {
		t.Fatalf("passkey name %q", name)
	}

	// An account link replaces the earlier one, works once, and expires.
	user := f.user(testutil.UserOptions{Username: "lost"})
	first, err := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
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
	signIn, err := f.svc.EnrollPasskey(f.ctx, request(), user.ID, link.ID, credential())
	if err != nil || signIn.Kind != SignInSession {
		t.Fatalf("enroll: %+v, %v", signIn, err)
	}
	_, err = f.svc.EnrollPasskey(f.ctx, request(), user.ID, link.ID, credential())
	expectCode(t, "enroll twice", err, "bad_request")

	third, _ := f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	thirdToken := third.URL[strings.IndexByte(third.URL, '#')+1:]
	f.advance(accountLinkTTL + 1)
	_, err = f.svc.ResolvePasskeyLink(f.ctx, thirdToken)
	expectCode(t, "expired link", err, "not_found")
	f.svc.now = timeNow

	_, err = f.svc.CreateAccountPasskeyLink(f.ctx, "00000000-0000-0000-0000-000000000000")
	expectCode(t, "link for unknown user", err, "not_found")
	f.settings.set(func(s *fakeSettings) { s.passkeyEnabled = false })
	_, err = f.svc.CreateInvite(f.ctx)
	expectCode(t, "invite with passkeys off", err, "passkeys_disabled")
	_, err = f.svc.CreateAccountPasskeyLink(f.ctx, user.ID)
	expectCode(t, "link with passkeys off", err, "passkeys_disabled")
}

func TestOpenSignUpAndProfile(t *testing.T) {
	f := newFixture(t)
	f.settings.set(func(s *fakeSettings) { s.openRegistrations = true; s.defaultQuota = ptr(int64(5 << 30)) })
	f.user(testutil.UserOptions{Username: "Taken"})

	plan, err := f.svc.PrepareSignUp(f.ctx, "taken", "", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.CreatePasskeyAccount(f.ctx, plan, credential())
	expectCode(t, "taken username", err, "username_taken")
	_, err = f.svc.PrepareSignUp(f.ctx, "a/b", "", false)
	expectCode(t, "invalid username", err, "invalid_username")

	plan, _ = f.svc.PrepareSignUp(f.ctx, "fresh", "", false)
	user, err := f.svc.CreatePasskeyAccount(f.ctx, plan, credential())
	if err != nil || user.Role != RoleUser || user.StorageQuotaBytes == nil || *user.StorageQuotaBytes != 5<<30 {
		t.Fatalf("open sign-up: %+v, %v", user, err)
	}

	// Profile updates.
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: ptr("TAKEN")})
	expectCode(t, "rename to taken", err, "username_taken")
	updated, err := f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{
		Username: ptr(" Fresh "), DisplayName: ptr("  Fresh Face "), ClipAnnouncementsEnabled: ptr(false),
	})
	if err != nil || updated.Username != "Fresh" || *updated.DisplayName != "Fresh Face" || updated.ClipAnnouncementsEnabled {
		t.Fatalf("update: %+v, %v", updated, err)
	}
	updated, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{DisplayName: ptr("")})
	if err != nil || updated.DisplayName != nil {
		t.Fatalf("clear display name: %+v, %v", updated, err)
	}
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{DisplayName: ptr("a\tb")})
	expectCode(t, "control display name", err, "invalid_display_name")

	// While the provider manages usernames, only resending the current one
	// passes.
	f.settings.set(func(s *fakeSettings) { s.oidcUsable = true; s.oidc.ManageUsernames = true })
	f.link(user.ID, "fresh") // label "fresh" is a usable username claim
	authUser, err := f.svc.AuthUser(f.ctx, updated)
	if err != nil || !authUser.OIDCManaged.Username {
		t.Fatalf("oidcManaged: %+v, %v", authUser.OIDCManaged, err)
	}
	_, err = f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: ptr("renamed")})
	expectCode(t, "managed rename", err, "username_managed")
	if _, err := f.svc.UpdateProfile(f.ctx, user.ID, ProfilePatch{Username: ptr("Fresh")}); err != nil {
		t.Fatalf("resend managed username: %v", err)
	}
}

// Setup happens once: of two concurrent first-admin sign-ups one wins, and
// the store records setup as complete.
func TestSetupOnce(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	store, err := config.Load(ctx, pool, testutil.Env(t, "postgres://unused/db", nil), logx.Discard())
	if err != nil {
		t.Fatal(err)
	}
	svc := New(Options{
		Pool: pool, Settings: store, Sessions: testutil.Sessions(pool),
		PublicServerURL: "https://alloy.example", Production: true,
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

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := plan
			p.Username = []string{"root", "root2"}[i]
			_, errs[i] = svc.CreatePasskeyAccount(ctx, p, credential())
		}(i)
	}
	wg.Wait()
	codes := map[string]int{}
	for _, err := range errs {
		codes[errCode(err)]++
	}
	if codes[""] != 1 || codes["bad_request"] != 1 {
		t.Fatalf("two first admins: %v", codes)
	}
	if svc.SetupRequired() {
		t.Fatal("setup still required")
	}
	var admins int
	pool.QueryRow(ctx, `select count(*) from "user" where role = 'admin'`).Scan(&admins)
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

	// A development server on a loopback URL skips the token.
	dev := newSetupToken("", false, "http://localhost:2552")
	if dev.enforced {
		t.Error("loopback development setup enforces the token")
	}
	if !newSetupToken("", true, "http://localhost:2552").enforced || !newSetupToken("x", false, "http://127.0.0.1").enforced {
		t.Error("token not enforced")
	}
}
