package identity

import (
	"regexp"
	"testing"

	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// A recovery key is stored as the unpadded base64url SHA-256 of
// the normalized key, and a typed form that must match that hash.
const (
	normalizedKey = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	storedHash    = "KPDYUzxwC1WSbq75Jir5CY1yy-BJN2O0R1vxHNXBrKw"
	typedKey      = " o123-4567 89ab-cdef-ghjk-mnpq-rstv-wxyz "
)

func TestRecoveryKeyHash(t *testing.T) {
	if got := recoveryKeyMatches(typedKey, storedHash); got != storedHash {
		t.Fatalf("typed key: got %q, want %q", got, storedHash)
	}
	if got := recoveryKeyMatches(normalizedKey, storedHash); got != storedHash {
		t.Fatalf("key: got %q", got)
	}
	for _, wrong := range []string{
		"0123456789ABCDEFGHJKMNPQRSTVWXYY", // another key
		"0123456789ABCDEFGHJKMNPQRSTVWXY",  // too short
		"0123456789ABCDEFGHJKMNPQRSTVWXYZ0",
		"0123456789ABCDEFGHJKMNPQRSTVWXYU", // U is not in the alphabet
		"",
	} {
		if got := recoveryKeyMatches(wrong, storedHash); got != "" {
			t.Errorf("recoveryKeyMatches(%q) matched", wrong)
		}
	}
	if got := recoveryKeyMatches(normalizedKey, ""); got != "" {
		t.Error("matched without a stored hash")
	}
}

func TestNormalizeRecoveryKey(t *testing.T) {
	cases := map[string]string{
		typedKey: normalizedKey,
		"0123-4567-89AB-CDEF-GHJK-MNPQ-RSTV-WXYZ": normalizedKey,
		"0123456789abcdefghjkmnpqrstvwxyz":        normalizedKey,
		"O123456789ABCDEFGHJKMNPQRSTVWXYZ":        normalizedKey,
		"0i23456789ABCDEFGHJKMNPQRSTVWXYZ":        "01" + normalizedKey[2:],
		"0l23456789ABCDEFGHJKMNPQRSTVWXYZ":        "01" + normalizedKey[2:],
		"0123456789ABCDEFGHJKMNPQRSTVWXYZ\u3000":  normalizedKey,
		"0123456789ABCDEFGHJKMNPQRSTVWXßZ":        "", // ß upper-cases to SS: 33 characters
		"0123456789ABCDEFGHJKMNPQRSTVWXß":         "0123456789ABCDEFGHJKMNPQRSTVWXSS",
		"0123456789ABCDEFGHJKMNPQRSTVWXY_":        "",
		"0123456789ABCDEFGHJKMNPQRSTVWXYZ0123":    "",
		"\x00123456789ABCDEFGHJKMNPQRSTVWXYZ":     "",
		"0123456789ABCDEFGHJKMNPQRSTVWXYZ\u0085":  normalizedKey,
		"0123456789ABCDEFGHJKMNPQRSTVWXYZ\t\n-- ": normalizedKey,
	}
	for in, want := range cases {
		if got := normalizeRecoveryKey(in); got != want {
			t.Errorf("normalizeRecoveryKey(%q) = %q, want %q", in, got, want)
		}
	}
}

var recoveryKeyFormat = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){7}$`)

func TestRecoveryRoundTrip(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{Username: "Recoverer"})
	f.passkey(user.ID)

	status, err := f.svc.RecoveryKeyStatus(f.ctx, user.ID)
	if err != nil || status.CreatedAt != nil {
		t.Fatalf("status before: %+v, %v", status, err)
	}
	key, err := f.svc.RotateRecoveryKey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID))
	if err != nil || !recoveryKeyFormat.MatchString(key.RecoveryKey) {
		t.Fatalf("rotate: %+v, %v", key, err)
	}
	status, err = f.svc.RecoveryKeyStatus(f.ctx, user.ID)
	if err != nil || status.CreatedAt == nil || status.CreatedAt.String() != key.CreatedAt.String() {
		t.Fatalf("status after: %+v, %v (key made %s)", status, err, key.CreatedAt)
	}

	// A wrong key, a wrong username and a missing account answer alike.
	_, err = f.svc.StartRecovery(f.ctx, "recoverer", normalizedKey)
	expectCode(t, "wrong key", err, "bad_request")
	_, err = f.svc.StartRecovery(f.ctx, "nobody", key.RecoveryKey)
	expectCode(t, "unknown user", err, "bad_request")

	target, err := f.svc.StartRecovery(f.ctx, "  RECOVERER ", key.RecoveryKey)
	if err != nil || target.User.ID != user.ID {
		t.Fatalf("start: %+v, %v", target, err)
	}

	// Two recoveries started on one key: one wins.
	testutil.SessionCookie(t, f.pool, user.ID)
	testutil.Exec(t, f.pool, `insert into api_token (user_id, name, token_prefix, token_hash, permissions)
		values ($1, 'script', 'funkbild_pat_abcdef', 'hash', ARRAY['clips:read'])`, user.ID)
	credentials := []webauthn.Registration{identitytest.Credential(t), identitytest.Credential(t)}
	var keys [2]*NewRecoveryKey
	winner := expectOneWinner(t, "bad_request", func(i int) error {
		signIn, key, err := f.svc.FinishRecovery(f.ctx, request(), user.ID, target.RecoveryHash, credentials[i])
		if err == nil && signIn.Kind != SignInSession {
			t.Errorf("recovery %d: sign-in kind %v", i, signIn.Kind)
		}
		keys[i] = key
		return err
	})
	newKey := keys[winner]
	if newKey == nil {
		t.Fatal("winning recovery returned no new key")
	}

	// The old key is used up, the new one works, the old sessions are gone
	// and the winning recovery's passkey was added.
	_, err = f.svc.StartRecovery(f.ctx, "recoverer", key.RecoveryKey)
	expectCode(t, "used key", err, "bad_request")
	if _, err := f.svc.StartRecovery(f.ctx, "recoverer", newKey.RecoveryKey); err != nil {
		t.Fatalf("new key: %v", err)
	}
	sessions := testutil.Value[int](t, f.pool, `select count(*) from auth_session where user_id = $1`, user.ID)
	passkeys := testutil.Value[int](t, f.pool, `select count(*) from user_passkey where user_id = $1`, user.ID)
	if sessions != 1 || passkeys != 2 {
		t.Fatalf("after recovery: %d sessions (want only the new one), %d passkeys (want 2)", sessions, passkeys)
	}
	if tokens := testutil.Value[int](t, f.pool, `select count(*) from api_token where user_id = $1`, user.ID); tokens != 0 {
		t.Fatalf("after recovery: %d API tokens survive", tokens)
	}

	// Banned accounts are refused once the key matches; passkeys off refuses
	// first.
	testutil.Exec(t, f.pool,
		`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, user.ID)
	_, err = f.svc.StartRecovery(f.ctx, "recoverer", newKey.RecoveryKey)
	expectCode(t, "banned", err, "account_banned")
	f.settings.SetPasskeys(false)
	_, err = f.svc.StartRecovery(f.ctx, "recoverer", newKey.RecoveryKey)
	expectCode(t, "passkeys off", err, "passkeys_disabled")
	_, err = f.svc.RotateRecoveryKey(f.ctx, user.ID, testutil.WebSession(t, f.pool, user.ID))
	expectCode(t, "rotate with passkeys off", err, "passkeys_disabled")
}
