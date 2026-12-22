package identity

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// PasskeyNameMaxLength bounds a passkey's display name, in code points.
const PasskeyNameMaxLength = 64

// StoredPasskey is a user_passkey row as WebAuthn needs it: to exclude a
// user's credentials from a new registration, and to verify a sign-in.
type StoredPasskey struct {
	ID           string
	UserID       string
	CredentialID string
	Transports   *string
	webauthn.Credential
}

// Passkey is the Passkey schema.
type Passkey struct {
	ID         string     `json:"id"`
	Name       *string    `json:"name"`
	CreatedAt  httpx.Time `json:"createdAt"`
	DeviceType string     `json:"deviceType"`
}

const passkeyColumns = `id, name, created_at, device_type`

func scanPasskey(row pgx.Row) (Passkey, error) {
	var p Passkey
	err := row.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.DeviceType)
	return p, err
}

// NormalizePasskeyName trims a passkey name; an empty or blank name, or
// nil, clears it. Longer than 64 characters is a validation error on
// "name".
func NormalizePasskeyName(name *string) (*string, error) {
	if name == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*name)
	if utf8.RuneCountInString(trimmed) > PasskeyNameMaxLength {
		return nil, httpx.ValidationFailed("request body", httpx.Issue{
			Path:    "name",
			Message: fmt.Sprintf("Must be at most %d characters", PasskeyNameMaxLength),
		})
	}
	if trimmed == "" {
		return nil, nil
	}
	return &trimmed, nil
}

// ListPasskeys returns the user's passkeys, oldest first (listMyPasskeys).
func (s *Service) ListPasskeys(ctx context.Context, userID string) ([]Passkey, error) {
	return db.Collect(ctx, s.pool, func(row pgx.CollectableRow) (Passkey, error) { return scanPasskey(row) },
		`select `+passkeyColumns+` from user_passkey where user_id = $1 order by created_at`, userID)
}

const storedPasskeyColumns = `id, user_id, credential_id, public_key, counter, transports`

func scanStoredPasskey(row pgx.Row) (StoredPasskey, error) {
	var p StoredPasskey
	var publicKey string
	err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &publicKey, &p.Counter, &p.Transports)
	if err != nil {
		return p, err
	}
	// Older rows may include trailing base64url padding.
	p.PublicKey, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(publicKey, "="))
	if err != nil {
		return p, fmt.Errorf("passkey %s: public key: %w", p.ID, err)
	}
	return p, nil
}

// PasskeyCredentials gives registration the credentials to exclude.
// WebAuthn reads transports directly from their comma-separated storage form.
func (s *Service) PasskeyCredentials(ctx context.Context, userID string) ([]webauthn.ExistingCredential, error) {
	return db.Collect(ctx, s.pool, func(row pgx.CollectableRow) (webauthn.ExistingCredential, error) {
		p, err := scanStoredPasskey(row)
		return webauthn.ExistingCredential{ID: p.CredentialID, Transports: p.Transports}, err
	}, `select `+storedPasskeyColumns+` from user_passkey where user_id = $1`, userID)
}

// A passkey stored without its user handle takes any: RecordPasskeyUse stores
// the first one that comes with a valid signature.
const userHandleMatches = `(user_handle is null or user_handle = $2)`

// FindPasskey returns the passkey a sign-in assertion names by credential id
// and user handle, or nil ("Passkey is not registered.").
func (s *Service) FindPasskey(ctx context.Context, credentialID, userHandle string) (*StoredPasskey, error) {
	p, err := scanStoredPasskey(s.pool.QueryRow(ctx,
		`select `+storedPasskeyColumns+` from user_passkey where credential_id = $1 and `+userHandleMatches,
		credentialID, userHandle))
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// RecordPasskeyUse stores the authenticator's new signature counter, and the
// user handle if none was stored, after a verified sign-in. False means that
// since FindPasskey the passkey was removed or got another handle, which must
// stop the sign-in.
func (s *Service) RecordPasskeyUse(ctx context.Context, passkeyID, userHandle string, counter int64) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`update user_passkey set user_handle = $2, counter = $3, last_used_at = $4, updated_at = $4
		 where id = $1 and `+userHandleMatches,
		passkeyID, userHandle, counter, s.now())
	return tag.RowsAffected() > 0, err
}

func insertPasskey(ctx context.Context, q db.Querier, userID string, c webauthn.Registration, name *string) (Passkey, error) {
	return scanPasskey(q.QueryRow(ctx,
		`insert into user_passkey
		   (user_id, user_handle, credential_id, public_key, counter, device_type, backed_up, transports, aaguid, name)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		 returning `+passkeyColumns,
		userID, webauthn.UserHandle(userID), c.CredentialID, base64.RawURLEncoding.EncodeToString(c.PublicKey), int64(c.Counter),
		c.DeviceType, c.BackedUp, db.NullIfEmpty(strings.Join(c.Transports, ",")), db.NullIfEmpty(c.AAGUID), name))
}

// AddPasskey stores a passkey the signed-in user registered
// (createMyPasskey). name is normalized as NormalizePasskeyName does.
// sessionID is the browser session that adds it. Whether passkeys are enabled
// is not checked.
func (s *Service) AddPasskey(ctx context.Context, userID, sessionID string, credential webauthn.Registration, name *string) (Passkey, error) {
	name, err := NormalizePasskeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	var created Passkey
	err = s.credentialTx(ctx, userID, sessionID, func(tx pgx.Tx) (err error) {
		created, err = insertPasskey(ctx, tx, userID, credential, name)
		return err
	})
	return created, err
}

// RenamePasskey sets the name of one of the user's passkeys
// (updateMyPasskey); nil or blank clears it. 404 "Passkey not found." for
// an id that does not exist or belongs to someone else.
func (s *Service) RenamePasskey(ctx context.Context, userID, passkeyID string, name *string) (Passkey, error) {
	name, err := NormalizePasskeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	if !httpx.IsUUID(passkeyID) {
		return Passkey{}, httpx.NotFound("Passkey not found.")
	}
	p, err := scanPasskey(s.pool.QueryRow(ctx,
		`update user_passkey set name = $3, updated_at = $4 where id = $1 and user_id = $2
		 returning `+passkeyColumns,
		passkeyID, userID, name, s.now()))
	if db.IsNoRows(err) {
		return Passkey{}, httpx.NotFound("Passkey not found.")
	}
	return p, err
}

// PasskeySignUpOpen reports whether anyone may create an account with a
// username and a passkey.
func (s *Service) PasskeySignUpOpen() bool {
	return s.settings.OpenRegistrations() && s.settings.PasskeyEnabled()
}

// SignUpPlan is what startPasskeySignUp decided: the id reserved for the
// account, which its first passkey carries as user handle, the normalized
// username, whether the account becomes the first admin, and the invite that
// admits it while registrations are closed. The handler stores it in the
// registration challenge and passes it back to CreatePasskeyAccount.
type SignUpPlan struct {
	UserID     string
	Username   string
	FirstAdmin bool
	// InviteID is the invite's challenge id, or "".
	InviteID string
}

// PrepareSignUp checks who may sign up, in this order (startPasskeySignUp):
//  1. Setup not finished: only in passkey setup mode (else 400 "Passkey
//     sign-up is currently disabled.") and only with setup access (else
//     403 SetupAccessRequired). The account becomes the first admin; the
//     invite is ignored.
//  2. An invite: passkeys must be on (400), and the token must name an
//     unexpired, unused invite (404 PasskeyLinkInvalid; a link for an
//     existing account is not an invite). The invite is only read here.
//  3. Otherwise open registrations and passkeys must both be on (400).
//
// Then the username is normalized (400 invalid_username). Availability is
// checked when the account is created.
func (s *Service) PrepareSignUp(ctx context.Context, username, inviteToken string, setupAccess bool) (SignUpPlan, error) {
	plan := SignUpPlan{UserID: httpx.NewUUID()}
	switch {
	case s.SetupRequired():
		// With single sign-on configured, the provider names the admin.
		if s.SetupMode() != SetupModePasskey {
			return plan, httpx.BadRequest(PasskeySignUpDisabled)
		}
		if !setupAccess {
			return plan, httpx.NewError(http.StatusForbidden, "forbidden", SetupAccessRequired)
		}
		plan.FirstAdmin = true
	case inviteToken != "":
		if !s.settings.PasskeyEnabled() {
			return plan, httpx.BadRequest(PasskeySignUpDisabled)
		}
		link, err := s.FindPasskeyLink(ctx, inviteToken)
		if err != nil {
			return plan, err
		}
		// A link for an account adds a passkey to it and creates nothing.
		if link == nil || link.User != nil {
			return plan, httpx.NotFound(PasskeyLinkInvalid)
		}
		plan.InviteID = link.ID
	case !s.PasskeySignUpOpen():
		return plan, httpx.BadRequest(PasskeySignUpDisabled)
	}
	name, err := NormalizeUsername(username)
	if err != nil {
		return plan, err
	}
	plan.Username = name
	return plan, nil
}

// CreatePasskeyAccount creates the account a passkey sign-up registered,
// with its passkey named "<username>'s passkey" (finishPasskeySignUp). The
// rules of PrepareSignUp apply again inside the creating transaction:
//   - first admin: the admin and the setup-complete mark are written in one
//     transaction under the admin-access lock; a second attempt gets 400
//     "Setup is already complete.". The handler checks setup access again
//     before calling, and clears funkbild_setup_access after;
//   - invite: passkeys must still be on, and the invite is used up in the
//     same transaction (400 PasskeyLinkInvalid when it is gone);
//   - open sign-up: registrations and passkeys must still be on.
//
// The handler then creates the session with Sessions.Create.
func (s *Service) CreatePasskeyAccount(ctx context.Context, plan SignUpPlan, credential webauthn.Registration) (*auth.User, error) {
	create := func(tx pgx.Tx) (*auth.User, error) {
		user, err := s.createUser(ctx, tx, plan.UserID, plan.Username, plan.FirstAdmin)
		if err != nil {
			return nil, err
		}
		name := user.Username + "'s passkey"
		if _, err := insertPasskey(ctx, tx, user.ID, credential, &name); err != nil {
			return nil, err
		}
		return user, nil
	}
	if plan.FirstAdmin {
		var user *auth.User
		err := s.createFirstAdmin(ctx, func(tx pgx.Tx) error {
			var err error
			user, err = create(tx)
			return err
		})
		return user, err
	}
	if plan.InviteID == "" {
		if !s.PasskeySignUpOpen() {
			return nil, httpx.BadRequest(PasskeySignUpDisabled)
		}
		return db.TxValue(ctx, s.pool, create)
	}
	if !s.settings.PasskeyEnabled() {
		return nil, httpx.BadRequest(PasskeySignUpDisabled)
	}
	return db.TxValue(ctx, s.pool, func(tx pgx.Tx) (*auth.User, error) {
		used, err := s.consumePasskeyLink(ctx, tx, plan.InviteID)
		if err != nil {
			return nil, err
		}
		if !used {
			return nil, httpx.BadRequest(PasskeyLinkInvalid)
		}
		return create(tx)
	})
}

// EnrollPasskey adds the passkey registered through an account's passkey
// link and uses the link up, in one transaction, then signs in as a passkey
// sign-in does (finishPasskeyEnroll). The passkey stays added when the
// sign-in is refused. A link gone or expired since the options is 400
// PasskeyLinkInvalid.
func (s *Service) EnrollPasskey(ctx context.Context, r *http.Request, userID, linkID string, credential webauthn.Registration) (*SignIn, error) {
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		used, err := s.consumePasskeyLink(ctx, tx, linkID)
		if err != nil {
			return err
		}
		if !used {
			return httpx.BadRequest(PasskeyLinkInvalid)
		}
		_, err = insertPasskey(ctx, tx, userID, credential, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.CompleteSignIn(ctx, r, userID)
}
