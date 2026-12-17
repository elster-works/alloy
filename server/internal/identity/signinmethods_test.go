package identity

import (
	"testing"

	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity/identitytest"
	"github.com/zekurio/alloy/server/internal/testutil"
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
	f.link(user.ID, "sub-1")
	expectCode(t, "OIDC off", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "last_sign_in_method")
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
	expectCode(t, "with a linked account", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "")

	expectCode(t, "unlink the last account", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-1"), "last_sign_in_method")
	f.link(user.ID, "sub-2")
	expectCode(t, "unlink unknown", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-x"), "not_found")
	expectCode(t, "unlink one of two", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-1"), "")

	// Passkeys count only while passkeys are on.
	f.passkey(user.ID)
	f.settings.SetPasskeys(false)
	expectCode(t, "passkeys off", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-2"), "last_sign_in_method")

	// With no usable method at all, the method check runs before the
	// existence check, so even an unknown id is refused.
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
	expectCode(t, "unknown id without a method", f.svc.DeletePasskey(f.ctx, user.ID, a.ID), "last_sign_in_method")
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
	expectCode(t, "passkeys off", check(f.ctx, config.SignInMethods{OIDCUsable: true}), "admin_sign_in_method_required")
	expectCode(t, "passkeys on", check(f.ctx, config.SignInMethods{PasskeyEnabled: true}), "")
	expectCode(t, "startup", f.svc.CheckSignInConfig(f.ctx), "")

	// A quota change alone is no access change.
	quota := AdminUserPatch{}
	quota.StorageQuotaBytes.Set, quota.StorageQuotaBytes.Value = true, 1<<30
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

// TestDisabledChangeIsReported checks that every commit that disables or
// reactivates an account reports it (the server drops its clip counts then),
// and that a change of something else, or a refused one, does not.
func TestDisabledChangeIsReported(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	status := func(s string) AdminUserPatch { return AdminUserPatch{Status: &s} }
	for _, step := range []struct {
		name string
		run  func() error
		want int32
	}{
		{"self-disable", func() error {
			_, err := f.svc.DisableSelf(f.ctx, user.ID)
			return err
		}, 1},
		{"self-reactivate", func() error {
			_, err := f.svc.ReactivateSelf(f.ctx, user.ID)
			return err
		}, 1},
		{"quota", func() error {
			_, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, AdminUserPatch{
				StorageQuotaBytes: httpx.Optional[int64]{Set: true, Value: 1 << 30},
			})
			return err
		}, 0},
		{"suspend", func() error {
			_, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, status(StatusDisabled))
			return err
		}, 1},
		{"self-reactivate while suspended", func() error {
			result, err := f.svc.ReactivateSelf(f.ctx, user.ID)
			if err == nil && result != ReactivationSuspended {
				t.Errorf("reactivating a suspended account: result %d", result)
			}
			return err
		}, 0},
		{"activate", func() error {
			_, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, status(StatusActive))
			return err
		}, 1},
		{"begin deletion", func() error {
			_, err := f.svc.BeginDeletion(f.ctx, user.ID, DisabledBySelf)
			return err
		}, 1},
	} {
		before := f.disabledChanges.Load()
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := f.disabledChanges.Load() - before; got != step.want {
			t.Errorf("%s reported %d changes, want %d", step.name, got, step.want)
		}
	}
}
