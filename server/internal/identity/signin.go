package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// The reactivation token behind the funkbild_account_reactivation cookie lives
// as long as the cookie.
const reactivationTTL = 10 * time.Minute

// SignInKind is the outcome of CompleteSignIn.
type SignInKind int

const (
	// SignInSession: a session was created.
	SignInSession SignInKind = iota
	// SignInNeedsReactivation: the owner disabled the account; a
	// reactivation token was issued.
	SignInNeedsReactivation
	// SignInRefusedBanned: an administrator suspended the account.
	SignInRefusedBanned
)

// SignIn is the result of signing a verified identity in to its account.
type SignIn struct {
	Kind SignInKind
	// Token and Session are set for SignInSession.
	Token   string
	Session *auth.SessionData
	// ReactivationToken is set for SignInNeedsReactivation.
	ReactivationToken string
}

// Apply writes the cookies the result calls for and returns the API error
// for a sign-in that did not create a session:
//   - session: sets the session cookies, clears funkbild_account_reactivation;
//   - reactivation required: sets funkbild_account_reactivation, returns 409
//     account_reactivation_required;
//   - banned: clears funkbild_account_reactivation, returns 403
//     account_banned.
func (si *SignIn) Apply(w http.ResponseWriter, cookies auth.Cookies) error {
	switch si.Kind {
	case SignInSession:
		cookies.ClearAccountReactivation(w)
		cookies.SetSession(w, si.Token)
		return nil
	case SignInNeedsReactivation:
		cookies.SetAccountReactivation(w, si.ReactivationToken)
		return AccountReactivationRequired()
	default:
		cookies.ClearAccountReactivation(w)
		return AccountBanned()
	}
}

// CompleteSignIn signs userID in after a verified passkey, recovery, link
// or OIDC identity. The account's state decides: an active account gets a
// session, one its owner disabled gets a reactivation token, a suspended one
// is refused. The session is created with the account row locked; if the
// account was disabled between the state read and that lock, the state is
// read again once.
func (s *Service) CompleteSignIn(ctx context.Context, r *http.Request, userID string) (*SignIn, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var state AccountState
		err := s.pool.QueryRow(ctx,
			`select status, disabled_at, admin_suspended_at from "user" where id = $1`, userID,
		).Scan(&state.Status, &state.DisabledAt, &state.AdminSuspendedAt)
		if db.IsNoRows(err) {
			return nil, httpx.BadRequest("Account not found.")
		}
		if err != nil {
			return nil, err
		}
		switch state.SignInState() {
		case SignInBanned:
			return &SignIn{Kind: SignInRefusedBanned}, nil
		case SignInReactivationRequired:
			token, err := s.beginReactivation(ctx, userID)
			if err != nil {
				return nil, err
			}
			return &SignIn{Kind: SignInNeedsReactivation, ReactivationToken: token}, nil
		}
		token, data, err := s.sessions.Create(ctx, r, userID)
		if errors.Is(err, auth.ErrInactiveAccount) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &SignIn{Kind: SignInSession, Token: token, Session: data}, nil
	}
	return nil, httpx.BadRequest("Account state changed during sign-in. Try again.")
}

// beginReactivation issues the single-use token a reactivation finishes
// with. It is stored as is: it only reactivates and signs in an account its
// owner disabled, and lives ten minutes.
func (s *Service) beginReactivation(ctx context.Context, userID string) (string, error) {
	token := auth.RandomToken(32)
	_, err := s.insertChallenge(ctx, s.pool, purposeReactivation, token, token, nil, &userID, reactivationTTL)
	return token, err
}

// ReactivateAccount is reactivateAccount: it uses up the token from the
// funkbild_account_reactivation cookie (the handler clears the cookie on every
// outcome), reactivates the account, and signs in.
func (s *Service) ReactivateAccount(ctx context.Context, r *http.Request, token string) (*SignIn, error) {
	if token == "" {
		return nil, httpx.BadRequest(reactivationExpired)
	}
	row, err := s.consumeChallenge(ctx, s.pool, purposeReactivation, token, token)
	if err != nil {
		return nil, err
	}
	if row == nil || row.UserID == nil {
		return nil, httpx.BadRequest(reactivationExpired)
	}
	userID := *row.UserID
	result, err := s.ReactivateSelf(ctx, userID)
	if err != nil {
		return nil, err
	}
	switch result {
	case ReactivationNotFound:
		return nil, httpx.BadRequest(reactivationExpired)
	case ReactivationSuspended:
		return nil, AccountBanned()
	}
	return s.CompleteSignIn(ctx, r, userID)
}
