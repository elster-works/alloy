package identity

import (
	"sync"
	"testing"

	"github.com/zekurio/alloy/server/internal/config"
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
	f.settings.set(func(s *fakeSettings) { s.oidcUsable = true })
	expectCode(t, "with a linked account", f.svc.DeletePasskey(f.ctx, user.ID, b.ID), "")

	expectCode(t, "unlink the last account", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-1"), "last_sign_in_method")
	f.link(user.ID, "sub-2")
	expectCode(t, "unlink unknown", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-x"), "not_found")
	expectCode(t, "unlink one of two", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-1"), "")

	// Passkeys count only while passkeys are on.
	f.passkey(user.ID)
	f.settings.set(func(s *fakeSettings) { s.passkeyEnabled = false })
	expectCode(t, "passkeys off", f.svc.UnlinkOAuthAccount(f.ctx, user.ID, "sub-2"), "last_sign_in_method")

	// With no usable method at all, the method check runs before the
	// existence check, so even an unknown id is refused.
	f.settings.set(func(s *fakeSettings) { s.oidcUsable = false })
	expectCode(t, "unknown id without a method", f.svc.DeletePasskey(f.ctx, user.ID, a.ID), "last_sign_in_method")
}

// Two requests removing a user's last two passkeys at once: exactly one may
// win.
func TestDeletePasskeyConcurrent(t *testing.T) {
	f := newFixture(t)
	for round := 0; round < 10; round++ {
		user := f.user(testutil.UserOptions{})
		ids := []string{f.passkey(user.ID).ID, f.passkey(user.ID).ID}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				errs[i] = f.svc.DeletePasskey(f.ctx, user.ID, ids[i])
			}(i)
		}
		close(start)
		wg.Wait()
		codes := map[string]int{}
		for _, err := range errs {
			codes[errCode(err)]++
		}
		if codes[""] != 1 || codes["last_sign_in_method"] != 1 {
			t.Fatalf("round %d: outcomes %v, want one success and one last_sign_in_method", round, codes)
		}
		var left int
		f.pool.QueryRow(f.ctx, `select count(*) from user_passkey where user_id = $1`, user.ID).Scan(&left)
		if left != 1 {
			t.Fatalf("round %d: %d passkeys left, want 1", round, left)
		}
	}
}

func TestLastAdminRules(t *testing.T) {
	f := newFixture(t)
	admin := f.user(testutil.UserOptions{Role: RoleAdmin})
	f.passkey(admin.ID)
	keyless := f.user(testutil.UserOptions{Role: RoleAdmin}) // an admin without a method

	// The only admin with a method cannot be demoted, disabled or
	// self-disabled; the admin without one can.
	_, err := f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, AdminUserPatch{Role: ptr(RoleUser)})
	expectCode(t, "demote last admin", err, "last_admin_sign_in")
	_, err = f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, AdminUserPatch{Status: ptr(StatusDisabled)})
	expectCode(t, "suspend last admin", err, "last_admin_sign_in")
	_, err = f.svc.DisableSelf(f.ctx, admin.ID)
	expectCode(t, "self-disable last admin", err, "last_admin_sign_in")
	found, err := f.svc.UpdateUserAsAdmin(f.ctx, keyless.ID, AdminUserPatch{Role: ptr(RoleUser)})
	if err != nil || !found {
		t.Fatalf("demote keyless admin: %v, %v", found, err)
	}
	found, err = f.svc.UpdateUserAsAdmin(f.ctx, "00000000-0000-0000-0000-000000000000", AdminUserPatch{Role: ptr(RoleUser)})
	if err != nil || found {
		t.Fatalf("unknown user: %v, %v", found, err)
	}

	// The lockout check refuses turning off the only method the admins have.
	check := f.svc.LockoutCheck()
	expectCode(t, "passkeys off", check(f.ctx, config.SignInMethods{OIDCUsable: true}), "admin_sign_in_method_required")
	expectCode(t, "passkeys on", check(f.ctx, config.SignInMethods{PasskeyEnabled: true}), "")
	expectCode(t, "startup", f.svc.CheckSignInConfig(f.ctx), "")

	// A quota change alone is no access change.
	quota := AdminUserPatch{}
	quota.StorageQuotaBytes.Set, quota.StorageQuotaBytes.Value = true, 1<<30
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, admin.ID, quota); err != nil {
		t.Fatalf("quota: %v", err)
	}
	var stored *int64
	f.pool.QueryRow(f.ctx, `select storage_quota_bytes from "user" where id = $1`, admin.ID).Scan(&stored)
	if stored == nil || *stored != 1<<30 {
		t.Fatalf("quota stored %v", stored)
	}
}

// Two admins, each with a passkey, disabling each other at once: exactly one
// may succeed.
func TestLastAdminConcurrent(t *testing.T) {
	f := newFixture(t)
	for round := 0; round < 10; round++ {
		if _, err := f.pool.Exec(f.ctx, `update "user" set role = 'user' where role = 'admin'`); err != nil {
			t.Fatal(err)
		}
		admins := []string{
			f.user(testutil.UserOptions{Role: RoleAdmin}).ID,
			f.user(testutil.UserOptions{Role: RoleAdmin}).ID,
		}
		for _, id := range admins {
			f.passkey(id)
			testutil.SessionCookie(t, f.pool, id)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := range admins {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				if i == 0 {
					_, errs[i] = f.svc.UpdateUserAsAdmin(f.ctx, admins[i], AdminUserPatch{Status: ptr(StatusDisabled)})
				} else {
					_, _, errs[i] = f.svc.DisableUser(f.ctx, admins[i], DisabledBySelf)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		codes := map[string]int{}
		for _, err := range errs {
			codes[errCode(err)]++
		}
		if codes[""] != 1 || codes["last_admin_sign_in"] != 1 {
			t.Fatalf("round %d: outcomes %v, want one success and one last_admin_sign_in", round, codes)
		}
		var active int
		f.pool.QueryRow(f.ctx, `select count(*) from "user" where role = 'admin' and status = 'active'`).Scan(&active)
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
	var sessions int
	f.pool.QueryRow(f.ctx, `select count(*) from auth_session where user_id = $1`, user.ID).Scan(&sessions)
	if sessions != 0 {
		t.Fatalf("%d sessions after self-disable", sessions)
	}

	signIn, err := f.svc.CompleteSignIn(f.ctx, request(), user.ID)
	if err != nil || signIn.Kind != SignInNeedsReactivation || signIn.ReactivationToken == "" {
		t.Fatalf("sign-in of a self-disabled account: %+v, %v", signIn, err)
	}
	token := signIn.ReactivationToken

	// The token reactivates and signs in once.
	signIn, err = f.svc.ReactivateAccount(f.ctx, request(), token, nil)
	if err != nil || signIn.Kind != SignInSession || signIn.Session.User.Status != StatusActive {
		t.Fatalf("reactivate: %+v, %v", signIn, err)
	}
	_, err = f.svc.ReactivateAccount(f.ctx, request(), token, nil)
	expectCode(t, "reused reactivation token", err, "bad_request")
	_, err = f.svc.ReactivateAccount(f.ctx, request(), "", nil)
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
	_, err = f.svc.ReactivateAccount(f.ctx, request(), signIn.ReactivationToken, nil)
	expectCode(t, "expired reactivation token", err, "bad_request")
	f.svc.now = timeNow

	// An administrator's disable is a suspension: no reactivation.
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, AdminUserPatch{Status: ptr(StatusDisabled)}); err != nil {
		t.Fatal(err)
	}
	signIn, err = f.svc.CompleteSignIn(f.ctx, request(), user.ID)
	if err != nil || signIn.Kind != SignInRefusedBanned {
		t.Fatalf("sign-in of a suspended account: %+v, %v", signIn, err)
	}
	expectCode(t, "reactivate suspended", f.svc.ReactivateMe(f.ctx, user.ID), "account_banned")

	// An administrator reactivates.
	if _, err := f.svc.UpdateUserAsAdmin(f.ctx, user.ID, AdminUserPatch{Status: ptr(StatusActive)}); err != nil {
		t.Fatal(err)
	}
	var state AccountState
	f.pool.QueryRow(f.ctx, `select status, disabled_at, admin_suspended_at from "user" where id = $1`, user.ID).
		Scan(&state.Status, &state.DisabledAt, &state.AdminSuspendedAt)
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
	if _, err := f.pool.Exec(f.ctx, `insert into auth_session (token_hash, user_id, client_kind, expires_at)
  values ('device', $1, 'device', now() + interval '1 day')`, user.ID); err != nil {
		t.Fatal(err)
	}

	// Make revocation fail. Neither the disable nor the request may commit.
	if _, err := f.pool.Exec(f.ctx, `create table retained_session (id uuid references auth_session);
 insert into retained_session select id from auth_session where client_kind='device'`); err != nil {
		t.Fatal(err)
	}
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
	if _, err := f.pool.Exec(f.ctx, "drop table retained_session"); err != nil {
		t.Fatal(err)
	}
	if found, err := f.svc.BeginDeletion(f.ctx, user.ID, DisabledByAdministrator); err != nil || !found {
		t.Fatalf("begin deletion: %v", err)
	}
	check(true, 0)
}
