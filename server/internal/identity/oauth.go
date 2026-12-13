package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// A pending link lives as long as the OAuth state it came from.
const pendingLinkTTL = 10 * time.Minute

// OAuthProfile is the identity the oidc package read from a verified token
// response, in the form this package stores. The JSON form is what a
// pending link stores; it must not change, so a pending link survives an
// upgrade.
type OAuthProfile struct {
	// ProviderAccountID is the subject (the configured UID claim). Required.
	ProviderAccountID string `json:"providerAccountId"`
	// UsernameHint is the username claim, trimmed, or nil. It becomes the
	// linked account's label and seeds the username.
	UsernameHint *string `json:"usernameHint"`
	// AvatarURL is the avatar claim when it is an http(s) URL, or nil.
	AvatarURL *string `json:"avatarUrl"`
	// Role is "user" or "admin" from the role claim, or nil when the
	// provider sent no usable role claim.
	Role *string `json:"role,omitempty"`
	// StorageQuotaBytes is the quota claim converted to bytes, or nil when
	// the provider sent no usable quota claim.
	StorageQuotaBytes *int64 `json:"storageQuotaBytes,omitempty"`
}

// LinkedAccount is the LinkedAccount schema.
type LinkedAccount struct {
	ID           string     `json:"id"`
	AccountID    string     `json:"accountId"`
	AccountLabel *string    `json:"accountLabel"`
	CreatedAt    httpx.Time `json:"createdAt"`
}

// PendingOAuthLink is the PendingOAuthLink schema.
type PendingOAuthLink struct {
	AccountLabel *string `json:"accountLabel"`
}

// ListLinkedAccounts returns the user's linked OIDC identities, oldest
// first, whether or not the provider is enabled (listMyLinkedAccounts).
func (s *Service) ListLinkedAccounts(ctx context.Context, userID string) ([]LinkedAccount, error) {
	rows, err := s.pool.Query(ctx,
		`select id, provider_account_id, account_label, created_at from auth_account
		 where user_id = $1 and provider_id = $2 order by created_at`, userID, oidcProviderID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (LinkedAccount, error) {
		var a LinkedAccount
		err := row.Scan(&a.ID, &a.AccountID, &a.AccountLabel, &a.CreatedAt)
		return a, err
	})
}

type linkedAccountRow struct {
	ID     string
	UserID string
}

func findLinkedAccount(ctx context.Context, q db.Querier, providerAccountID string) (*linkedAccountRow, error) {
	var row linkedAccountRow
	err := q.QueryRow(ctx,
		`select id, user_id from auth_account where provider_id = $1 and provider_account_id = $2 limit 1`,
		oidcProviderID, providerAccountID,
	).Scan(&row.ID, &row.UserID)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Service) updateLinkedAccount(ctx context.Context, accountID string, profile OAuthProfile) error {
	_, err := s.pool.Exec(ctx,
		`update auth_account set account_label = $2, updated_at = $3 where id = $1`,
		accountID, profile.UsernameHint, s.now())
	return err
}

// insertLinkedAccount links the identity to userID. With ignoreConflict an
// identity linked meanwhile is not an error; linked then reports false.
func insertLinkedAccount(ctx context.Context, q db.Querier, userID string, profile OAuthProfile, ignoreConflict bool) (linked bool, err error) {
	query := `insert into auth_account (user_id, provider_id, provider_account_id, account_label)
		 values ($1, $2, $3, $4)`
	if ignoreConflict {
		query += ` on conflict do nothing`
	}
	tag, err := q.Exec(ctx, query, userID, oidcProviderID, profile.ProviderAccountID, profile.UsernameHint)
	return tag.RowsAffected() > 0, err
}

// oidcManagesUsernames reports whether OIDC sign-ins set the usernames of
// linked users.
func (s *Service) oidcManagesUsernames() bool {
	return s.settings.OIDCUsable() && s.settings.OIDC().ManageUsernames
}

// oidcManagesUsername reports whether the user's username is managed by the
// provider, so they cannot edit it: while the provider manages usernames and
// a linked identity's last sign-in sent a usable username claim. A provider
// that sends none hands the username back to the user.
func (s *Service) oidcManagesUsername(ctx context.Context, userID string) (bool, error) {
	if !s.oidcManagesUsernames() {
		return false, nil
	}
	rows, err := s.pool.Query(ctx,
		`select account_label from auth_account where user_id = $1 and provider_id = $2`,
		userID, oidcProviderID)
	if err != nil {
		return false, err
	}
	labels, err := pgx.CollectRows(rows, pgx.RowTo[*string])
	if err != nil {
		return false, err
	}
	for _, label := range labels {
		if UsernameFromHint(label) != "" {
			return true, nil
		}
	}
	return false, nil
}

// createOAuthUser inserts the account for a new OIDC identity: a unique
// username from the username claim, the role claim's role (or role), and
// the quota claim or the default quota.
func (s *Service) createOAuthUser(ctx context.Context, tx pgx.Tx, profile OAuthProfile, role string) (string, error) {
	username, err := GenerateUniqueUsername(ctx, tx, profile.UsernameHint)
	if err != nil {
		return "", err
	}
	quota := s.settings.Limits().DefaultStorageQuotaBytes
	if profile.StorageQuotaBytes != nil {
		quota = profile.StorageQuotaBytes
	}
	var id string
	err = tx.QueryRow(ctx,
		`insert into "user" (username, role, storage_quota_bytes) values ($1, $2, $3) returning id`,
		username, role, quota,
	).Scan(&id)
	return id, err
}

func profileRole(profile OAuthProfile) string {
	if profile.Role != nil {
		return *profile.Role
	}
	return RoleUser
}

// CreateUserForOAuth creates a user for an OIDC identity no user is linked
// to yet, and links it. Requires the provider to allow sign-up.
func (s *Service) CreateUserForOAuth(ctx context.Context, profile OAuthProfile) (string, error) {
	if err := validateProfile(profile); err != nil {
		return "", err
	}
	if !s.settings.OIDC().AllowSignUp {
		return "", httpx.BadRequest(oauthNoLinkedAccount)
	}
	userID, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		id, err := s.createOAuthUser(ctx, tx, profile, profileRole(profile))
		if err != nil {
			return "", err
		}
		linked, err := insertLinkedAccount(ctx, tx, id, profile, true)
		if err != nil {
			return "", err
		}
		if !linked {
			// Linked meanwhile, necessarily to another user: the new one
			// did not exist.
			return "", httpx.BadRequest(oauthLinkedElsewhere)
		}
		return id, nil
	})
	if err != nil {
		return "", err
	}
	if err := s.syncOAuthUserRole(ctx, userID, profile); err != nil {
		return "", err
	}
	s.syncOAuthAvatar(ctx, userID, profile)
	return userID, nil
}

// CreateFirstAdminForOAuth creates the first admin for an OIDC identity and
// finishes setup. The caller checked that the role claim marks it as an
// admin; sign-up being off does not apply.
func (s *Service) CreateFirstAdminForOAuth(ctx context.Context, profile OAuthProfile) (string, error) {
	if err := validateProfile(profile); err != nil {
		return "", err
	}
	var userID string
	err := s.createFirstAdmin(ctx, func(tx pgx.Tx) error {
		id, err := s.createOAuthUser(ctx, tx, profile, RoleAdmin)
		if err != nil {
			return err
		}
		linked, err := insertLinkedAccount(ctx, tx, id, profile, true)
		if err != nil {
			return err
		}
		if !linked {
			return httpx.BadRequest(oauthLinkedElsewhere)
		}
		userID = id
		return nil
	})
	if err != nil {
		return "", err
	}
	s.syncOAuthAvatar(ctx, userID, profile)
	return userID, nil
}

// LinkOAuthAccount links an OIDC identity to the signed-in user (the link
// mode of the callback, and linkPendingOAuth), syncing role, managed
// username and missing avatar as a sign-in would. 400 when the identity is
// linked to another user. The caller checked that the provider is usable
// and the session is the one that started the link.
func (s *Service) LinkOAuthAccount(ctx context.Context, userID string, profile OAuthProfile) error {
	if err := validateProfile(profile); err != nil {
		return err
	}
	existing, err := findLinkedAccount(ctx, s.pool, profile.ProviderAccountID)
	if err != nil {
		return err
	}
	if existing != nil && existing.UserID != userID {
		return httpx.BadRequest(oauthLinkedElsewhere)
	}
	if existing != nil {
		if err := s.updateLinkedAccount(ctx, existing.ID, profile); err != nil {
			return err
		}
		s.syncOAuthProfile(ctx, userID, profile)
		return nil
	}
	if _, err := insertLinkedAccount(ctx, s.pool, userID, profile, false); err != nil {
		if db.IsUniqueViolation(err, "auth_account_provider_account_idx") {
			return httpx.BadRequest(oauthLinkedElsewhere)
		}
		return err
	}
	if err := s.syncOAuthUserRole(ctx, userID, profile); err != nil {
		return err
	}
	s.syncOAuthProfile(ctx, userID, profile)
	return nil
}

// OAuthResolution is how a sign-in identity maps to an account.
type OAuthResolution int

const (
	// OAuthMatched: the identity is linked to an account.
	OAuthMatched OAuthResolution = iota
	// OAuthCreated: a new account was created for it.
	OAuthCreated
	// OAuthLinkRequired: its username claim names an existing account,
	// whose owner has to sign in and link it.
	OAuthLinkRequired
	// OAuthFirstAdmin: setup was pending and it became the first admin.
	OAuthFirstAdmin
)

func (k OAuthResolution) String() string {
	switch k {
	case OAuthMatched:
		return "matched"
	case OAuthCreated:
		return "created"
	case OAuthLinkRequired:
		return "link-required"
	case OAuthFirstAdmin:
		return "first-admin"
	}
	return "unknown"
}

// resolveSignInUser finds or creates the account for a sign-in identity.
// A linked identity syncs its label, role, managed username and avatar.
func (s *Service) resolveSignInUser(ctx context.Context, profile OAuthProfile) (OAuthResolution, string, error) {
	existing, err := findLinkedAccount(ctx, s.pool, profile.ProviderAccountID)
	if err != nil {
		return 0, "", err
	}
	if existing != nil {
		if err := s.updateLinkedAccount(ctx, existing.ID, profile); err != nil {
			return 0, "", err
		}
		if err := s.syncOAuthUserRole(ctx, existing.UserID, profile); err != nil {
			return 0, "", err
		}
		s.syncOAuthProfile(ctx, existing.UserID, profile)
		return OAuthMatched, existing.UserID, nil
	}

	// Linking on the claim alone would hand the local account to whoever
	// controls that claim at the provider, so the user proves they own it
	// by signing in first.
	match, err := findUserIDByUsernameHint(ctx, s.pool, profile.UsernameHint)
	if err != nil {
		return 0, "", err
	}
	if match != "" {
		return OAuthLinkRequired, match, nil
	}
	id, err := s.CreateUserForOAuth(ctx, profile)
	return OAuthCreated, id, err
}

// OAuthSignInResult is the outcome of OAuthSignIn.
type OAuthSignInResult struct {
	Kind   OAuthResolution
	UserID string
	// SignIn is set unless Kind is OAuthLinkRequired. For OAuthFirstAdmin
	// the handler applies its cookies and redirects to the callback URL
	// whatever its kind.
	SignIn *SignIn
	// PendingToken is set for OAuthLinkRequired: the value of the
	// alloy_oauth_pending_link cookie. The handler sets it and sends the
	// browser to the login page with link=true.
	PendingToken string
}

// OAuthSignIn is the sign-in mode of handleOAuthCallback, after the oidc
// package exchanged the code and read the profile:
//   - setup pending: only an identity whose role claim says admin is
//     accepted (400 otherwise); it becomes the first admin and signs in;
//   - a linked identity signs in to its account;
//   - an unlinked identity whose username claim names an existing,
//     non-suspended account is saved as a pending link;
//   - otherwise a new account is created (when the provider allows
//     sign-up) and signs in.
//
// The caller turns errors into the oauth_error redirect: an *httpx.Error's
// message is safe to show, any other error shows OAuthGenericFailure.
func (s *Service) OAuthSignIn(ctx context.Context, r *http.Request, callbackURL string, profile OAuthProfile) (*OAuthSignInResult, error) {
	if err := validateProfile(profile); err != nil {
		return nil, err
	}
	// Until an admin exists, the provider decides who becomes one: only an
	// identity its role claim marks as admin gets in, and no setup token is
	// asked for.
	if s.SetupRequired() {
		if profile.Role == nil || *profile.Role != RoleAdmin {
			s.log.Warn("refused an OIDC sign-in during setup: its " + s.settings.OIDC().RoleClaim +
				" claim does not say admin")
			return nil, httpx.BadRequest(setupAdminClaimRequired)
		}
		userID, err := s.CreateFirstAdminForOAuth(ctx, profile)
		if err != nil {
			return nil, err
		}
		s.log.Info("OIDC sign-in created admin", "user", userID)
		signIn, err := s.CompleteSignIn(ctx, r, userID)
		if err != nil {
			return nil, err
		}
		return &OAuthSignInResult{Kind: OAuthFirstAdmin, UserID: userID, SignIn: signIn}, nil
	}

	kind, userID, err := s.resolveSignInUser(ctx, profile)
	if err != nil {
		return nil, err
	}
	if kind == OAuthLinkRequired {
		s.log.Info("OIDC sign-in matched an existing username; asking to link", "user", userID)
		token, err := s.SavePendingOAuthLink(ctx, callbackURL, profile)
		if err != nil {
			return nil, err
		}
		return &OAuthSignInResult{Kind: kind, UserID: userID, PendingToken: token}, nil
	}
	s.log.Info("OIDC sign-in "+kind.String()+" user", "user", userID)
	signIn, err := s.CompleteSignIn(ctx, r, userID)
	if err != nil {
		return nil, err
	}
	return &OAuthSignInResult{Kind: kind, UserID: userID, SignIn: signIn}, nil
}

// syncOAuthProfile copies the provider's profile over on every sign-in and
// link: the username while the provider manages usernames, and the avatar
// for a user who has none yet. Failures are logged, never returned.
func (s *Service) syncOAuthProfile(ctx context.Context, userID string, profile OAuthProfile) {
	if s.oidcManagesUsernames() {
		s.syncOAuthUsername(ctx, userID, profile)
	}
	s.syncOAuthAvatar(ctx, userID, profile)
}

func (s *Service) syncOAuthAvatar(ctx context.Context, userID string, profile OAuthProfile) {
	if s.syncAvatar != nil && profile.AvatarURL != nil {
		s.syncAvatar(ctx, userID, *profile.AvatarURL)
	}
}

func (s *Service) syncOAuthUsername(ctx context.Context, userID string, profile OAuthProfile) {
	username := UsernameFromHint(profile.UsernameHint)
	if username == "" {
		return
	}
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx, `select username from "user" where id = $1 for update`, userID).Scan(&current)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if current == username {
			return nil
		}
		// Another user keeps a name they already hold, so a clash leaves the
		// current username in place until a later sign-in finds it free.
		var taken bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from "user" where lower(username) = $1 and id <> $2)`,
			strings.ToLower(username), userID,
		).Scan(&taken); err != nil {
			return err
		}
		if taken {
			s.log.Warn("kept username: OIDC username is taken", "user", userID, "username", username)
			return nil
		}
		_, err = tx.Exec(ctx, `update "user" set username = $2, updated_at = $3 where id = $1`,
			userID, username, s.now())
		return err
	})
	if err != nil {
		s.log.Warn("username sync failed", "user", userID, "err", err)
	}
}

// syncOAuthUserRole applies the role claim, under the admin-access lock. A
// demotion that would leave no admin able to sign in is skipped and logged.
func (s *Service) syncOAuthUserRole(ctx context.Context, userID string, profile OAuthProfile) error {
	if profile.Role == nil {
		return nil
	}
	role := *profile.Role
	var skipped error
	err := s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		var current, status string
		err := tx.QueryRow(ctx, `select role, status from "user" where id = $1 for update`, userID).
			Scan(&current, &status)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if current == role {
			return nil
		}
		if current == RoleAdmin && status == StatusActive && role != RoleAdmin {
			if err := s.assertCanRemoveAdmin(ctx, tx, userID); err != nil {
				if isLastAdminSignIn(err) {
					skipped = err
					return nil
				}
				return err
			}
		}
		_, err = tx.Exec(ctx, `update "user" set role = $2, updated_at = $3 where id = $1`, userID, role, s.now())
		return err
	})
	if skipped != nil {
		s.log.Warn("skipped OAuth role demotion", "user", userID, "err", skipped)
	}
	return err
}

func validateProfile(profile OAuthProfile) error {
	if profile.ProviderAccountID == "" {
		return httpx.BadRequest("OAuth profile is missing a subject.")
	}
	if profile.Role != nil && !validRole(*profile.Role) {
		return errors.New("identity: OAuth profile role must be user or admin")
	}
	return nil
}

type pendingLinkPayload struct {
	// CallbackURL is where the sign-in started, already checked against the
	// trusted origins.
	CallbackURL string        `json:"callbackURL"`
	Profile     *OAuthProfile `json:"profile"`
}

// pendingLinkFromPayload reads a stored payload, or nil when it does not
// hold a whole link.
func pendingLinkFromPayload(raw json.RawMessage) (callbackURL string, profile *OAuthProfile) {
	var payload pendingLinkPayload
	if json.Unmarshal(raw, &payload) != nil || payload.CallbackURL == "" || payload.Profile == nil {
		return "", nil
	}
	p := payload.Profile
	if p.ProviderAccountID == "" || (p.Role != nil && !validRole(*p.Role)) {
		return "", nil
	}
	return payload.CallbackURL, p
}

// SavePendingOAuthLink keeps a verified sign-in identity whose username claim
// named an existing account, for ten minutes, and returns the token for the
// alloy_oauth_pending_link cookie. The HttpOnly cookie ties it to the
// browser that went through the callback: whoever controls a matching claim
// at the provider cannot hand their identity to someone else's session.
func (s *Service) SavePendingOAuthLink(ctx context.Context, callbackURL string, profile OAuthProfile) (string, error) {
	token := auth.RandomToken(32)
	payload := pendingLinkPayload{CallbackURL: callbackURL, Profile: &profile}
	_, err := s.insertChallenge(ctx, s.pool, purposeOAuthPendingLink, token, token, payload, nil, pendingLinkTTL)
	return token, err
}

// PendingOAuthLink is what the login page shows about this browser's pending
// link (getPendingOAuthLink), or nil when the token names no live record;
// the handler then clears the cookie.
func (s *Service) PendingOAuthLink(ctx context.Context, token string) (*PendingOAuthLink, error) {
	if token == "" {
		return nil, nil
	}
	row, err := s.findChallenge(ctx, purposeOAuthPendingLink, token, token)
	if err != nil || row == nil {
		return nil, err
	}
	_, profile := pendingLinkFromPayload(row.Payload)
	if profile == nil {
		return nil, nil
	}
	return &PendingOAuthLink{AccountLabel: profile.UsernameHint}, nil
}

// DiscardPendingOAuthLink deletes the record a token names, if any
// (discardPendingOAuthLink).
func (s *Service) DiscardPendingOAuthLink(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	_, err := s.consumeChallenge(ctx, s.pool, purposeOAuthPendingLink, token, token)
	return err
}

func (s *Service) consumePendingOAuthLink(ctx context.Context, token string) (string, *OAuthProfile, error) {
	if token == "" {
		return "", nil, httpx.BadRequest(oauthExpired)
	}
	row, err := s.consumeChallenge(ctx, s.pool, purposeOAuthPendingLink, token, token)
	if err != nil {
		return "", nil, err
	}
	if row == nil {
		return "", nil, httpx.BadRequest(oauthExpired)
	}
	callbackURL, profile := pendingLinkFromPayload(row.Payload)
	if profile == nil {
		return "", nil, httpx.BadRequest(oauthExpired)
	}
	return callbackURL, profile, nil
}

// LinkPendingOAuth uses up the pending link and links its identity to the
// signed-in user (linkPendingOAuth), returning the callback URL the sign-in
// started from. The handler clears the cookie before calling.
func (s *Service) LinkPendingOAuth(ctx context.Context, token, userID string) (string, error) {
	callbackURL, profile, err := s.consumePendingOAuthLink(ctx, token)
	if err != nil {
		return "", s.oauthFailure("link", err)
	}
	// Single sign-on may have been turned off since the callback.
	if !s.settings.OIDCUsable() {
		return "", OAuthDisabled()
	}
	if err := s.LinkOAuthAccount(ctx, userID, *profile); err != nil {
		return "", s.oauthFailure("link", err)
	}
	s.log.Info("linked pending OIDC account", "user", userID)
	return callbackURL, nil
}

// SignUpPendingOAuth uses up the pending link, creates a new account for its
// identity instead, and signs in (signUpPendingOAuth). It returns the stored
// callback URL; the handler adds welcome=true. The handler refuses a request
// that carries any session before calling, and clears the cookie.
func (s *Service) SignUpPendingOAuth(ctx context.Context, r *http.Request, token string) (*SignIn, string, error) {
	callbackURL, profile, err := s.consumePendingOAuthLink(ctx, token)
	if err != nil {
		return nil, "", s.oauthFailure("sign-up", err)
	}
	// signUpPendingOAuth lists no oauth_disabled code, so this is a plain
	// bad_request with the same message.
	if !s.settings.OIDCUsable() {
		return nil, "", httpx.BadRequest(OAuthDisabled().Message)
	}
	userID, err := s.CreateUserForOAuth(ctx, *profile)
	if err != nil {
		return nil, "", s.oauthFailure("sign-up", err)
	}
	s.log.Info("OIDC sign-in created user", "user", userID)
	signIn, err := s.CompleteSignIn(ctx, r, userID)
	if err != nil {
		return nil, "", s.oauthFailure("sign-up", err)
	}
	return signIn, callbackURL, nil
}

// oauthFailure passes this package's API errors through and turns anything
// else into a 400 with the generic message: account writes carry provider
// data, so a database error is logged, not shown.
func (s *Service) oauthFailure(action string, err error) error {
	if _, ok := httpx.AsError(err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	s.log.Warn("pending "+action+" failed", "err", err)
	return httpx.BadRequest(OAuthGenericFailure).WithCause(err)
}
