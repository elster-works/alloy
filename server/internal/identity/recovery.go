package identity

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// A recovery key gets someone back into an account after they lose every
// passkey: with the username and the key they create a new passkey and are
// signed in. There is one key per account. It is shown once, when it is
// made, and the server keeps only its hash. Using it replaces it, so a key
// works once.

// Crockford base32: no I, L, O or U, so a key survives being read aloud or
// copied by hand.
const recoveryAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// Compared against when there is no key, so a missing account or key takes
// as long to refuse as a wrong key.
var dummyRecoveryHash = strings.Repeat("0", 43)

var upperCaser = cases.Upper(language.Und)

// NewRecoveryKey is a freshly made key, shown this once (the NewRecoveryKey
// schema).
type NewRecoveryKey struct {
	RecoveryKey string     `json:"recoveryKey"`
	CreatedAt   httpx.Time `json:"createdAt"`
}

// RecoveryKeyStatus says whether an account has a key (the
// RecoveryKeyStatus schema).
type RecoveryKeyStatus struct {
	CreatedAt *httpx.Time `json:"createdAt"`
}

// normalizeRecoveryKey reads a typed key as it was generated: upper case,
// without whitespace and hyphens, and with the letters the alphabet leaves
// out read as the digits they look like. "" when that is not a whole key.
func normalizeRecoveryKey(value string) string {
	// Full Unicode upper-casing, as JavaScript's toUpperCase did.
	upper := upperCaser.String(value)
	var b strings.Builder
	b.Grow(32)
	for _, r := range upper {
		switch {
		case r == '-' || unicode.IsSpace(r):
			continue
		case r == 'I' || r == 'L':
			r = '1'
		case r == 'O':
			r = '0'
		}
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return ""
		}
		b.WriteRune(r)
		if b.Len() > 32 {
			return ""
		}
	}
	if b.Len() != 32 {
		return ""
	}
	return b.String()
}

// recoveryKeyMatches returns the hash of a presented key when it is the
// stored one, else "". storedHash is "" for an account without a key, or no
// account. The comparison always runs, so every refusal takes as long.
func recoveryKeyMatches(value, storedHash string) string {
	normalized := normalizeRecoveryKey(value)
	hash := auth.HashToken(normalized)
	compareTo := storedHash
	if compareTo == "" {
		compareTo = dummyRecoveryHash
	}
	matches := auth.ConstantTimeEqual(hash, compareTo)
	if normalized == "" || storedHash == "" || !matches {
		return ""
	}
	return hash
}

// generateRecoveryKey returns a new key and its stored hash. The key has
// 160 bits of entropy, so SHA-256 needs no slow password hash.
func (s *Service) generateRecoveryKey() (hash string, key NewRecoveryKey) {
	var raw [20]byte
	rand.Read(raw[:]) //nolint:errcheck // never fails on supported platforms
	var normalized [32]byte
	bits, buffer, n := 0, uint32(0), 0
	for _, b := range raw {
		buffer = buffer<<8 | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			normalized[n] = recoveryAlphabet[(buffer>>bits)&31]
			n++
		}
	}
	var formatted strings.Builder
	for i := 0; i < 32; i += 4 {
		if i > 0 {
			formatted.WriteByte('-')
		}
		formatted.Write(normalized[i : i+4])
	}
	// Millisecond precision, so the stored instant equals the returned one.
	createdAt := s.now().UTC().Truncate(time.Millisecond)
	return auth.HashToken(string(normalized[:])), NewRecoveryKey{
		RecoveryKey: formatted.String(),
		CreatedAt:   httpx.Time(createdAt),
	}
}

// RecoveryKeyStatus reports when the user's key was made, if they have one
// (getMyRecoveryKey).
func (s *Service) RecoveryKeyStatus(ctx context.Context, userID string) (RecoveryKeyStatus, error) {
	var createdAt time.Time
	err := s.pool.QueryRow(ctx,
		`select created_at from user_recovery_key where user_id = $1`, userID).Scan(&createdAt)
	if db.IsNoRows(err) {
		return RecoveryKeyStatus{}, nil
	}
	if err != nil {
		return RecoveryKeyStatus{}, err
	}
	return RecoveryKeyStatus{CreatedAt: httpx.TimePtr(&createdAt)}, nil
}

// RotateRecoveryKey makes the user a key in place of the one they had
// (rotateMyRecoveryKey). Refused while passkeys are off: a key only works
// through a passkey registration, and with 401 when the browser session
// sessionID has ended.
func (s *Service) RotateRecoveryKey(ctx context.Context, userID, sessionID string) (NewRecoveryKey, error) {
	if !s.settings.PasskeyEnabled() {
		return NewRecoveryKey{}, PasskeysDisabled(PasskeySignInDisabled)
	}
	hash, key := s.generateRecoveryKey()
	err := s.credentialTx(ctx, userID, sessionID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`insert into user_recovery_key (user_id, secret_hash, created_at) values ($1, $2, $3)
			 on conflict (user_id) do update set secret_hash = excluded.secret_hash, created_at = excluded.created_at`,
			userID, hash, time.Time(key.CreatedAt))
		return err
	})
	if err != nil {
		return NewRecoveryKey{}, err
	}
	return key, nil
}

// RecoveryTarget is the account a recovery key opened, and the hash of the
// key that opened it, to carry in the registration challenge.
type RecoveryTarget struct {
	User         auth.User
	RecoveryHash string
}

// StartRecovery checks a username and recovery key (startAccountRecovery).
// The username matches case-insensitively after trimming. A wrong key, a
// malformed key, an unknown username and an account without a key all get
// the same 400 in the same time. With a matching key, an account an
// administrator suspended gets AccountBanned; one its owner disabled may go
// on and is asked to reactivate when the recovery finishes.
func (s *Service) StartRecovery(ctx context.Context, username, recoveryKey string) (*RecoveryTarget, error) {
	if !s.settings.PasskeyEnabled() {
		return nil, PasskeysDisabled(PasskeySignInDisabled)
	}
	var target RecoveryTarget
	var storedHash *string
	targets := append(auth.UserScanTargets(&target.User), &storedHash)
	err := s.pool.QueryRow(ctx,
		`select `+auth.UserColumns+`, k.secret_hash
		 from "user" u
		 left join user_recovery_key k on k.user_id = u.id
		 where lower(u.username) = $1
		 limit 1`, strings.ToLower(strings.TrimSpace(username)),
	).Scan(targets...)
	found := err == nil
	if err != nil && !db.IsNoRows(err) {
		return nil, err
	}
	stored := ""
	if found && storedHash != nil {
		stored = *storedHash
	}
	target.RecoveryHash = recoveryKeyMatches(recoveryKey, stored)
	if !found || target.RecoveryHash == "" {
		return nil, httpx.BadRequest(recoveryKeyMismatch)
	}
	if stateOf(&target.User).SignInState() == SignInBanned {
		return nil, AccountBanned()
	}
	return &target, nil
}

// recoverAccount swaps the presented key for a new one, adds the passkey,
// and ends the account's sessions, since whoever lost the passkeys may have
// lost a signed-in device with them. The swap only happens while the
// presented key is still the stored one, so of two recoveries started on
// one key, one wins.
func (s *Service) recoverAccount(ctx context.Context, userID, recoveryHash string, credential webauthn.Registration) (NewRecoveryKey, error) {
	hash, key := s.generateRecoveryKey()
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUserSignInMethods(ctx, tx, userID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`update user_recovery_key set secret_hash = $3, created_at = $4
			 where user_id = $1 and secret_hash = $2`,
			userID, recoveryHash, hash, time.Time(key.CreatedAt))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.BadRequest(recoveryKeyMismatch)
		}
		if _, err := insertPasskey(ctx, tx, userID, credential, nil); err != nil {
			return err
		}
		return auth.DeleteAllForUser(ctx, tx, userID)
	})
	// The commit may have gone through although its answer was lost.
	s.InvalidateUserSessions(userID)
	return key, err
}

// FinishRecovery completes a recovery whose registration the webauthn
// package verified (finishAccountRecovery): it replaces the key, adds the
// passkey, ends every session, then signs in as a passkey sign-in does. The
// key is returned only with a session; on a reactivation or ban result it
// was still replaced and the passkey added, but the new key is not shown.
func (s *Service) FinishRecovery(ctx context.Context, r *http.Request, userID, recoveryHash string, credential webauthn.Registration) (*SignIn, *NewRecoveryKey, error) {
	key, err := s.recoverAccount(ctx, userID, recoveryHash, credential)
	if err != nil {
		return nil, nil, err
	}
	signIn, err := s.CompleteSignIn(ctx, r, userID)
	if err != nil {
		return nil, nil, err
	}
	if signIn.Kind != SignInSession {
		return signIn, nil, nil
	}
	return signIn, &key, nil
}
