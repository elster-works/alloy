package identity

import (
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestDeletePasskeyKeepsASignInMethod(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	other := f.user(testutil.UserOptions{})
	a, b := f.passkey(user.ID), f.passkey(user.ID)
	foreign := f.passkey(other.ID)

	expectCode(t, "someone else's passkey", f.svc.DeletePasskey(f.ctx, user.ID, foreign.ID), "not_found")
	expectCode(t, "malformed id", f.svc.DeletePasskey(f.ctx, user.ID, "nope"), "not_found")
	expectCode(t, "first of two", f.svc.DeletePasskey(f.ctx, user.ID, a.ID), "")
	expectCode(t, "last passkey", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "last_sign_in_method")
	expectCode(t, "deleted id with another passkey left", f.svc.DeletePasskey(f.ctx, user.ID, a.ID), "not_found")

	// A linked account counts only while OIDC is usable.
	first := f.link(user.ID, "sub-1")
	expectCode(t, "OIDC off", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "last_sign_in_method")
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
	expectCode(t, "with a linked account", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "")

	expectCode(t, "unlink the last account", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, first), "last_sign_in_method")
	second := f.link(user.ID, "sub-2")
	foreignLink := f.link(other.ID, "sub-3")
	expectCode(t, "unlink someone else's", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, foreignLink), "not_found")
	expectCode(t, "unlink one of two", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, first), "")

	// Passkeys count only while passkeys are on.
	f.passkey(user.ID)
	f.settings.SetPasskeys(false)
	expectCode(t, "passkeys off", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, second), "last_sign_in_method")

	// With no usable method at all, the method check runs before the
	// existence check, so even an unknown id is refused.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	expectCode(t, "unknown id without a method", f.svc.DeletePasskey(f.ctx, user.ID, a.ID), "last_sign_in_method")
}

// A link that the configured provider cannot sign in is no way back in.
func TestUnusableLinksAreNoSignInMethod(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
	admin := f.user(testutil.UserOptions{Role: "admin"})
	other := f.user(testutil.UserOptions{Role: "admin"})
	adminKey := f.passkey(admin.ID)
	otherKey := f.passkey(other.ID)
	member := testutil.Value[string](t, f.pool, `select id from permission_group where slug = 'member'`)
	demote := AdminUserPatch{GroupIDs: &[]string{member}}

	for _, issuer := range []string{"", "https://old.example.com"} {
		identitytest.LinkFrom(t, f.pool, admin.ID, issuer, "sub-admin")
		identitytest.LinkFrom(t, f.pool, other.ID, issuer, "sub-other")
	}
	expectCode(t, "last passkey", f.svc.DeletePasskey(f.ctx, admin.ID, adminKey.ID), "last_sign_in_method")
	expectCode(t, "passkeys off", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(false, true, f.settings.OIDC())), "admin_sign_in_method_required")
	testutil.Exec(t, f.pool, `delete from user_passkey where id = $1`, otherKey.ID)
	_, err := f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, demote)
	expectCode(t, "demote the only admin who can sign in", err, "last_admin_sign_in")
	f.settings.SetPasskeys(false)
	expectCode(t, "startup without passkeys", f.svc.CheckSignInConfig(f.ctx), "admin_sign_in_method_required")
	f.settings.SetPasskeys(true)

	// Links of the configured provider count for all of it.
	f.link(admin.ID, "sub-admin")
	f.link(other.ID, "sub-other")
	f.settings.SetPasskeys(false)
	expectCode(t, "startup", f.svc.CheckSignInConfig(f.ctx), "")
	f.settings.SetPasskeys(true)
	expectCode(t, "last passkey with a working link", f.svc.DeletePasskey(f.ctx, admin.ID, adminKey.ID), "")

	// Pointing the settings at another provider would strand both admins.
	moved := f.settings.OIDC()
	moved.IssuerURL = "https://new.example.com"
	expectCode(t, "another provider", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(true, true, moved)), "admin_sign_in_method_required")
	renamed := f.settings.OIDC()
	renamed.UIDClaim = "email"
	expectCode(t, "another user ID claim", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(true, true, renamed)), "admin_sign_in_method_required")
	expectCode(t, "same provider", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(true, true, f.settings.OIDC())), "")

	_, err = f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, demote)
	expectCode(t, "demote with another admin linked", err, "")
}

// A link holds the value of the claim it was made with. After the claim changed
// it is no way to sign in, for its owner or for whoever has that value now.
func TestLinksOfAnotherUserIDClaim(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.OIDC.AllowSignUp = false })
	admin := f.user(testutil.UserOptions{Role: "admin"})
	key := f.passkey(admin.ID)
	f.link(admin.ID, "1001")

	f.settings.Update(func(s *identitytest.Values) { s.OIDC.UIDClaim = "employee_id" })
	expectCode(t, "last passkey", f.svc.DeletePasskey(f.ctx, admin.ID, key.ID), "last_sign_in_method")
	expectCode(t, "passkeys off", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(false, true, f.settings.OIDC())), "admin_sign_in_method_required")
	if accounts, err := f.svc.ListLinkedAccounts(f.ctx, admin.ID); err != nil || len(accounts) != 1 || accounts[0].Usable {
		t.Fatalf("listed: %+v, %v", accounts, err)
	}
	other := profile("1001", nil)
	other.UIDClaim = "employee_id"
	if _, err := f.svc.OAuthSignIn(f.ctx, request(), "/", other); errCode(err) != "bad_request" {
		t.Fatalf("somebody else's 1001 signed in: %v", err)
	}
	// Both values can be linked, and the old link works again with its claim.
	testutil.NoError(t, f.svc.LinkOAuthAccount(f.ctx, admin.ID, testutil.WebSession(t, f.pool, admin.ID), other))
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.UIDClaim = "sub" })
	if res, err := f.svc.OAuthSignIn(f.ctx, request(), "/", profile("1001", nil)); err != nil || res.UserID != admin.ID {
		t.Fatalf("with the old claim: %+v, %v", res, err)
	}
}

// Whoever lost a signed-in device ends its sessions, by recovering the account
// for example. A request of that device that is still running must not leave a
// way back in.
func TestEndedSessionAddsNoWayToSignIn(t *testing.T) {
	for name, attempt := range map[string]func(f *fixture, userID, sessionID string) error{
		"passkey": func(f *fixture, userID, sessionID string) error {
			_, err := f.svc.AddPasskey(f.ctx, userID, sessionID, identitytest.Credential(f.t), nil)
			return err
		},
		"recovery key": func(f *fixture, userID, sessionID string) error {
			_, err := f.svc.RotateRecoveryKey(f.ctx, userID, sessionID)
			return err
		},
		"linked account": func(f *fixture, userID, sessionID string) error {
			return f.svc.LinkOAuthAccount(f.ctx, userID, sessionID, profile("sub", nil))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			user := f.user(testutil.UserOptions{})
			session := testutil.WebSession(t, f.pool, user.ID)
			tx, err := f.pool.Begin(f.ctx)
			testutil.NoError(t, err)
			defer tx.Rollback(f.ctx)
			testutil.NoError(t, lockUserSignInMethods(f.ctx, tx, user.ID))
			testutil.NoError(t, auth.DeleteAllForUser(f.ctx, tx, user.ID))
			result := make(chan error, 1)
			go func() { result <- attempt(f, user.ID, session) }()
			testutil.Eventually(t, 10*time.Second, "the request to wait", func() (bool, string) {
				return testutil.Value[bool](t, f.pool, `select exists (select from pg_stat_activity
					where datname = current_database() and wait_event_type = 'Lock')`), ""
			})
			testutil.NoError(t, tx.Commit(f.ctx))
			expectCode(t, name, <-result, "unauthorized")
			if n := testutil.Value[int](t, f.pool, `select (select count(*) from user_passkey)
				+ (select count(*) from user_recovery_key) + (select count(*) from auth_account)`); n != 0 {
				t.Fatalf("%d credentials left", n)
			}
		})
	}
}

// Azure AD B2C names an issuer that its URL does not give away. Nothing may
// rest on such a link alone, but changes that keep every link must go through.
func TestLinksOfAnUnknownIssuer(t *testing.T) {
	const url = "https://contoso.b2clogin.com/contoso.onmicrosoft.com/policy/v2.0"
	const issuer = "https://contoso.b2clogin.com/11111111-2222-3333-4444-555555555555/v2.0/"
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true; s.OIDC.IssuerURL = url })
	admins := []string{f.user(testutil.UserOptions{Role: "admin"}).ID, f.user(testutil.UserOptions{Role: "admin"}).ID}
	identitytest.LinkFrom(t, f.pool, admins[0], issuer, "sub-0")
	key := f.passkey(admins[0])
	expectCode(t, "last passkey", f.svc.DeletePasskey(f.ctx, admins[0], key.ID), "last_sign_in_method")
	expectCode(t, "passkeys off", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(false, true, f.settings.OIDC())), "admin_sign_in_method_required")

	f.settings.SetPasskeys(false)
	expectCode(t, "startup", f.svc.CheckSignInConfig(f.ctx), "")
	expectCode(t, "a save that changes nothing", f.svc.LockoutCheck(f.ctx, f.svc.currentSignInMethods()), "")
	moved := f.settings.OIDC()
	moved.IssuerURL = "https://contoso.b2clogin.com/contoso.onmicrosoft.com/other/v2.0"
	expectCode(t, "another unknown issuer", f.svc.LockoutCheck(f.ctx, config.NewSignInMethods(false, true, moved)), "admin_sign_in_method_required")

	// Of two issuers either may be the real one; with the same one twice,
	// one admin can go.
	suspend := AdminUserPatch{Status: new(StatusDisabled)}
	identitytest.LinkFrom(t, f.pool, admins[1], strings.Replace(issuer, "1111", "9999", 1), "sub-1")
	_, err := f.svc.UpdateUserAsAdmin(f.ctx, admins[0], suspend)
	expectCode(t, "other admin at another issuer", err, "last_admin_sign_in")
	identitytest.LinkFrom(t, f.pool, admins[1], issuer, "sub-1")
	_, err = f.svc.UpdateUserAsAdmin(f.ctx, admins[0], suspend)
	expectCode(t, "other admin at the same issuer", err, "")
}

// Two requests removing a user's last two passkeys at once: exactly one may
// win.
func TestDeletePasskeyConcurrent(t *testing.T) {
	f := newFixture(t)
	for round := 0; round < 10; round++ {
		user := f.user(testutil.UserOptions{})
		ids := []string{f.passkey(user.ID).ID, f.passkey(user.ID).ID}
		expectOneWinner(t, "last_sign_in_method", func(i int) error {
			return f.svc.DeletePasskey(f.ctx, user.ID, ids[i])
		})
		left := testutil.Value[int](t, f.pool, `select count(*) from user_passkey where user_id = $1`, user.ID)
		if left != 1 {
			t.Fatalf("round %d: %d passkeys left, want 1", round, left)
		}
	}
}

func TestLastAdminRules(t *testing.T) {
	f := newFixture(t)
	memberGroupID := testutil.Value[string](t, f.pool, `select id from permission_group where slug = 'member'`)
	memberGroups := []string{memberGroupID}
	admin := f.user(testutil.UserOptions{Role: "admin"})
	f.passkey(admin.ID)
	keyless := f.user(testutil.UserOptions{Role: "admin"}) // an admin without a method

	// The only admin with a method cannot be demoted, disabled or
	// self-disabled; the admin without one can.
	_, err := f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, AdminUserPatch{GroupIDs: &memberGroups})
	expectCode(t, "demote last admin", err, "last_admin_sign_in")
	_, err = f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, AdminUserPatch{Status: new(StatusDisabled)})
	expectCode(t, "suspend last admin", err, "last_admin_sign_in")
	_, err = f.svc.DisableSelf(f.ctx, admin.ID)
	expectCode(t, "self-disable last admin", err, "last_admin_sign_in")
	found, err := f.svc.UpdateUserAsAdmin(f.ctx, keyless.ID, AdminUserPatch{GroupIDs: &memberGroups})
	if err != nil || !found {
		t.Fatalf("demote keyless admin: %v, %v", found, err)
	}
	found, err = f.svc.UpdateUserAsAdmin(f.ctx, "00000000-0000-0000-0000-000000000000", AdminUserPatch{GroupIDs: &memberGroups})
	if err != nil || found {
		t.Fatalf("unknown user: %v, %v", found, err)
	}

	// The lockout check refuses turning off the only method the admins have.
	check := f.svc.LockoutCheck
	expectCode(t, "passkeys off", check(f.ctx, config.NewSignInMethods(false, true, f.settings.OIDC())), "admin_sign_in_method_required")
	expectCode(t, "passkeys on", check(f.ctx, config.SignInMethods{PasskeyEnabled: true}), "")
	expectCode(t, "startup", f.svc.CheckSignInConfig(f.ctx), "")

	// A quota change alone is no access change.
	limit := storage.LimitQuotaRule(1 << 30)
	quota := AdminUserPatch{StorageQuotaOverride: &limit}
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, quota); err != nil {
		t.Fatalf("quota: %v", err)
	}
	stored := testutil.Value[*int64](t, f.pool, `select storage_quota_bytes from "user" where id = $1`, admin.ID)
	if stored == nil || *stored != 1<<30 {
		t.Fatalf("quota stored %v", stored)
	}
}

// Two admins, each with a passkey, disabling each other at once: exactly one
// may succeed.
func TestLastAdminConcurrent(t *testing.T) {
	f := newFixture(t)
	for round := 0; round < 10; round++ {
		testutil.Exec(t, f.pool, `delete from user_group where group_id = (select id from permission_group where slug = 'admin')`)
		admins := []string{
			f.user(testutil.UserOptions{Role: "admin"}).ID,
			f.user(testutil.UserOptions{Role: "admin"}).ID,
		}
		for _, id := range admins {
			f.passkey(id)
			testutil.SessionCookie(t, f.pool, id)
		}
		expectOneWinner(t, "last_admin_sign_in", func(i int) error {
			if i == 0 {
				_, err := f.svc.UpdateUserAsAdmin(f.ctx, admins[i], AdminUserPatch{Status: new(StatusDisabled)})
				return err
			}
			_, _, err := f.svc.DisableUser(f.ctx, admins[i], DisabledBySelf)
			return err
		})
		active := testutil.Value[int](t, f.pool, `
			select count(*) from "user" u
			where u.status = 'active'
			  and exists (select 1 from user_group ug join permission_group g on g.id = ug.group_id where ug.user_id = u.id and g.slug = 'admin')`)
		if active != 1 {
			t.Fatalf("round %d: %d active admins, want 1", round, active)
		}
	}
}

func TestAccountStates(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	testutil.SessionCookie(t, f.pool, user.ID)

	// Self-disable ends every session and leaves the account reactivatable.
	disabledAt, err := f.svc.DisableSelf(f.ctx, user.ID)
	if err != nil || disabledAt.IsZero() {
		t.Fatalf("disable self: %v", err)
	}
	sessions := testutil.Value[int](t, f.pool, `select count(*) from auth_session where user_id = $1`, user.ID)
	if sessions != 0 {
		t.Fatalf("%d sessions after self-disable", sessions)
	}

	signIn, err := f.svc.CompleteSignIn(f.ctx, request(), user.ID)
	if err != nil || signIn.Kind != SignInNeedsReactivation || signIn.ReactivationToken == "" {
		t.Fatalf("sign-in of a self-disabled account: %+v, %v", signIn, err)
	}
	token := signIn.ReactivationToken

	// The token reactivates and signs in once.
	signIn, err = f.svc.ReactivateAccount(f.ctx, request(), token)
	if err != nil || signIn.Kind != SignInSession || signIn.Session.User.Status != StatusActive {
		t.Fatalf("reactivate: %+v, %v", signIn, err)
	}
	_, err = f.svc.ReactivateAccount(f.ctx, request(), token)
	expectCode(t, "reused reactivation token", err, "bad_request")
	_, err = f.svc.ReactivateAccount(f.ctx, request(), "")
	expectCode(t, "no reactivation cookie", err, "bad_request")

	// An expired token is refused.
	if _, _, err := f.svc.DisableUser(f.ctx, user.ID, DisabledBySelf); err != nil {
		t.Fatal(err)
	}
	signIn, err = f.svc.CompleteSignIn(f.ctx, request(), user.ID)
	if err != nil || signIn.Kind != SignInNeedsReactivation {
		t.Fatalf("second sign-in: %+v, %v", signIn, err)
	}
	f.advance(reactivationTTL + 1)
	_, err = f.svc.ReactivateAccount(f.ctx, request(), signIn.ReactivationToken)
	expectCode(t, "expired reactivation token", err, "bad_request")
	f.svc.now = timeNow

	// An administrator's disable is a suspension: no reactivation.
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, AdminUserPatch{Status: new(StatusDisabled)}); err != nil {
		t.Fatal(err)
	}
	signIn, err = f.svc.CompleteSignIn(f.ctx, request(), user.ID)
	if err != nil || signIn.Kind != SignInRefusedBanned {
		t.Fatalf("sign-in of a suspended account: %+v, %v", signIn, err)
	}
	expectCode(t, "reactivate suspended", f.svc.ReactivateMe(f.ctx, user.ID), "account_banned")

	// An administrator reactivates.
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, AdminUserPatch{Status: new(StatusActive)}); err != nil {
		t.Fatal(err)
	}
	var state AccountState
	testutil.NoError(t, f.pool.QueryRow(f.ctx, `select status, disabled_at, admin_suspended_at from "user" where id = $1`, user.ID).
		Scan(&state.Status, &state.DisabledAt, &state.AdminSuspendedAt))
	if state.SignInState() != SignInActive || state.DisabledAt != nil || state.AdminSuspendedAt != nil {
		t.Fatalf("after admin reactivation: %+v", state)
	}
}

// Disabling an account and ending its credentials is one change: when the
// second half fails, the first must not stay behind.
func TestDisablingRevokesCredentialsAtomically(t *testing.T) {
	disable := map[string]func(*fixture, string) error{
		"self-disable": func(f *fixture, id string) error {
			_, err := f.svc.DisableSelf(f.ctx, id)
			return err
		},
		"suspension": func(f *fixture, id string) error {
			_, err := f.svc.UpdateUserAsAdmin(f.ctx, id, AdminUserPatch{Status: new(StatusDisabled)})
			return err
		},
	}
	for name, attempt := range disable {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			user := f.user(testutil.UserOptions{})
			testutil.SessionCookie(t, f.pool, user.ID)
			testutil.Exec(t, f.pool, `insert into api_token (user_id, name, token_prefix, token_hash, permissions)
				values ($1, 'cli', 'funkbild_abcd', 'hash', ARRAY['clips:read'])`, user.ID)
			check := func(status string, credentials int) {
				t.Helper()
				got := testutil.Value[string](t, f.pool, `select status from "user" where id = $1`, user.ID)
				left := testutil.Value[int](t, f.pool, `
					select (select count(*) from auth_session where user_id = $1)
					     + (select count(*) from api_token where user_id = $1)`, user.ID)
				if got != status || left != credentials {
					t.Fatalf("status %s with %d credentials, want %s with %d", got, left, status, credentials)
				}
			}

			testutil.Exec(t, f.pool, `create table retained_session (id uuid references auth_session)`)
			testutil.Exec(t, f.pool, `insert into retained_session select id from auth_session`)
			if err := attempt(f, user.ID); err == nil {
				t.Fatal("succeeded although the session could not be ended")
			}
			check(StatusActive, 2)

			testutil.Exec(t, f.pool, `drop table retained_session`)
			testutil.NoError(t, attempt(f, user.ID))
			check(StatusDisabled, 0)
		})
	}
}

func TestBeginDeletionRevokesSessionsAtomically(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	other := f.user(testutil.UserOptions{})
	testutil.SessionCookie(t, f.pool, user.ID)
	testutil.SessionCookie(t, f.pool, other.ID)
	testutil.Exec(t, f.pool, `insert into auth_session (token_hash, user_id, client_kind, permissions, expires_at)
  values ('device', $1, 'device', ARRAY['clips:read'], now() + interval '1 day')`, user.ID)

	// Make revocation fail. Neither the disable nor the request may commit.
	testutil.Exec(t, f.pool, `create table retained_session (id uuid references auth_session);
 insert into retained_session select id from auth_session where client_kind='device'`)
	if _, err := f.svc.BeginDeletion(f.ctx, user.ID, DisabledBySelf); err == nil {
		t.Fatal("deletion committed despite session revocation failure")
	}
	check := func(pending bool, sessions int) {
		t.Helper()
		var ok bool
		err := f.pool.QueryRow(f.ctx, `select (status='disabled')=$2 and (deletion_requested_at is not null)=$2
  and (select count(*) from auth_session where user_id=$1)=$3
  and (select count(*) from auth_session where user_id=$4)=1
  from "user" where id=$1`, user.ID, pending, sessions, other.ID).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("want pending=%t with %d sessions and other user untouched: %v", pending, sessions, err)
		}
	}
	check(false, 2)
	testutil.Exec(t, f.pool, "drop table retained_session")
	if found, err := f.svc.BeginDeletion(f.ctx, user.ID, DisabledByAdministrator); err != nil || !found {
		t.Fatalf("begin deletion: %v", err)
	}
	check(true, 0)
}
