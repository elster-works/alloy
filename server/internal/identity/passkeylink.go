package identity

import (
	"context"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// A passkey link lets its holder create a passkey without signing in first.
// An invite has no account: the holder picks a username and the passkey
// creates the account, also while registrations are closed. A link for an
// account adds a passkey to it, for someone who lost theirs. An admin makes
// both. The server stores only the token's hash, and using a link deletes
// it.
const (
	// An invite waits for someone to get around to it.
	inviteTTL = 7 * 24 * time.Hour
	// A link for an account opens an account that already holds someone's
	// clips, so it is short.
	accountLinkTTL = time.Hour
)

// AdminPasskeyLink is the AdminPasskeyLink schema.
type AdminPasskeyLink struct {
	URL       string     `json:"url"`
	ExpiresAt httpx.Time `json:"expiresAt"`
}

// PasskeyLinkTarget is the PasskeyLinkTarget schema: the account a link adds
// a passkey to, or null for an invite.
type PasskeyLinkTarget struct {
	Username *string `json:"username"`
}

// PasskeyLink is a live link. User is nil for an invite.
type PasskeyLink struct {
	ID   string
	User *PasskeyLinkUser
}

// PasskeyLinkUser is the account a link is for.
type PasskeyLinkUser struct {
	ID       string
	Username string
}

// createPasskeyLink makes an invite, or with userID a link for that
// account, which replaces the one the account had.
func (s *Service) createPasskeyLink(ctx context.Context, userID *string) (AdminPasskeyLink, error) {
	token := auth.RandomToken(32)
	hash := auth.HashToken(token)
	ttl := inviteTTL
	if userID != nil {
		ttl = accountLinkTTL
	}
	expiresAt := s.now().Add(ttl)
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		if userID != nil {
			if _, err := tx.Exec(ctx,
				`delete from auth_challenge where purpose = $1 and user_id = $2`, purposePasskeyLink, *userID,
			); err != nil {
				return err
			}
		}
		_, err := s.insertChallenge(ctx, tx, purposePasskeyLink, hash, hash, nil, userID, ttl)
		return err
	})
	if err != nil {
		return AdminPasskeyLink{}, err
	}
	// The token goes in the fragment, which browsers keep out of requests,
	// so no proxy or access log records it.
	return AdminPasskeyLink{URL: s.publicURL("/enroll", token), ExpiresAt: httpx.Time(expiresAt)}, nil
}

// publicURL resolves an absolute path against PublicServerURL, as
// new URL(path, base) did: any path of the base is replaced.
func (s *Service) publicURL(path, fragment string) string {
	u, err := url.Parse(s.publicServerURL)
	if err != nil {
		u = &url.URL{}
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = path, "", "", fragment
	return u.String()
}

// CreateInvite makes a single-use invite valid for seven days
// (createAdminInvite). Earlier invites stay valid. Refused with
// passkeys_disabled while passkeys are off.
func (s *Service) CreateInvite(ctx context.Context) (AdminPasskeyLink, error) {
	if !s.settings.PasskeyEnabled() {
		return AdminPasskeyLink{}, PasskeysDisabled(PasskeySignUpDisabled)
	}
	return s.createPasskeyLink(ctx, nil)
}

// CreateAccountPasskeyLink makes a one-hour link that adds a passkey to an
// existing account, replacing the account's earlier link
// (createAdminUserPasskeyLink). The account's status is not checked.
// Refused with passkeys_disabled while passkeys are off (before the user
// lookup); 404 "User not found" for an unknown account.
func (s *Service) CreateAccountPasskeyLink(ctx context.Context, userID string) (AdminPasskeyLink, error) {
	if !s.settings.PasskeyEnabled() {
		return AdminPasskeyLink{}, PasskeysDisabled(PasskeySignInDisabled)
	}
	exists := false
	if httpx.IsUUID(userID) {
		if err := s.pool.QueryRow(ctx,
			`select exists (select 1 from "user" where id = $1)`, userID).Scan(&exists); err != nil {
			return AdminPasskeyLink{}, err
		}
	}
	if !exists {
		return AdminPasskeyLink{}, httpx.NotFound("User not found")
	}
	return s.createPasskeyLink(ctx, &userID)
}

// FindPasskeyLink returns the live link a token belongs to without using it
// up, or nil (unknown, used, expired, or its account deleted).
func (s *Service) FindPasskeyLink(ctx context.Context, token string) (*PasskeyLink, error) {
	hash := auth.HashToken(token)
	var link PasskeyLink
	var userID, username *string
	err := s.pool.QueryRow(ctx,
		`select c.id, c.user_id, u.username
		 from auth_challenge c
		 left join "user" u on u.id = c.user_id
		 where c.purpose = $1 and c.identifier = $2 and c.challenge = $2 and c.expires_at > $3
		 limit 1`,
		purposePasskeyLink, hash, s.now(),
	).Scan(&link.ID, &userID, &username)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if userID != nil {
		if username == nil {
			return nil, nil
		}
		link.User = &PasskeyLinkUser{ID: *userID, Username: *username}
	}
	return &link, nil
}

// ResolvePasskeyLink says what a link is for (resolvePasskeyLink): the
// account's username, or null for an invite. Works whether or not passkeys
// are on. 404 PasskeyLinkInvalid for a dead link.
func (s *Service) ResolvePasskeyLink(ctx context.Context, token string) (PasskeyLinkTarget, error) {
	link, err := s.FindPasskeyLink(ctx, token)
	if err != nil {
		return PasskeyLinkTarget{}, err
	}
	if link == nil {
		return PasskeyLinkTarget{}, httpx.NotFound(PasskeyLinkInvalid)
	}
	if link.User == nil {
		return PasskeyLinkTarget{}, nil
	}
	return PasskeyLinkTarget{Username: &link.User.Username}, nil
}

// EnrollLink returns the account link a startPasskeyEnroll token names. The
// link is only read. passkeys_disabled while passkeys are off; 404
// PasskeyLinkInvalid for a dead link or an invite (invites go through
// sign-up). The handler starts the registration with the account's
// PasskeyCredentials excluded and stores link.ID with the challenge.
func (s *Service) EnrollLink(ctx context.Context, token string) (*PasskeyLink, error) {
	if !s.settings.PasskeyEnabled() {
		return nil, PasskeysDisabled(PasskeySignInDisabled)
	}
	link, err := s.FindPasskeyLink(ctx, token)
	if err != nil {
		return nil, err
	}
	if link == nil || link.User == nil {
		return nil, httpx.NotFound(PasskeyLinkInvalid)
	}
	return link, nil
}

// consumePasskeyLink uses the link up inside tx; false when it is gone or
// expired.
func (s *Service) consumePasskeyLink(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	row, err := s.consumeChallengeByID(ctx, tx, purposePasskeyLink, id)
	return row != nil, err
}
