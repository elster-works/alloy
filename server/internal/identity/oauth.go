package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// A pending link lives as long as the OAuth state it came from.
const pendingLinkTTL = 10 * time.Minute

// OAuthProfile is the identity the oidc package read from a verified token
// response, in the form this package stores. The JSON form is what a
// pending link stores.
type OAuthProfile struct {
	// Issuer is the ID token's validated issuer. Required: a subject names a
	// person only at the issuer that assigned it.
	Issuer string `json:"issuer"`
	// UIDClaim names the claim that ProviderAccountID holds, the subject by
	// default. Both are required.
	UIDClaim          string `json:"uidClaim"`
	ProviderAccountID string `json:"providerAccountId"`
	// UsernameHint is the username claim, trimmed, or nil. It becomes the
	// linked account's label and seeds the username.
	UsernameHint *string `json:"usernameHint"`
	// AvatarURL is the avatar claim when it is an http(s) URL, or nil.
	AvatarURL *string `json:"avatarUrl"`
	// A missing claim preserves memberships, while an explicit empty list
	// selects the default groups. Pending links must retain that distinction.
	Groups []string `json:"groups,omitzero"`
	// StorageQuota is the parsed per-user override from the quota claim, or
	// nil when absent/invalid.
	StorageQuota *storage.QuotaRule `json:"storageQuota,omitempty"`
	// StorageQuotaInvalid is true when the provider sent a non-empty quota
	// claim that could not be parsed; sync leaves the existing override alone.
	StorageQuotaInvalid bool `json:"storageQuotaInvalid,omitempty"`
}

func (p OAuthProfile) quotaOverride() storage.QuotaRule {
	if p.StorageQuota != nil && p.StorageQuota.Valid() {
		return p.StorageQuota.Normalized()
	}
	return storage.InheritQuotaRule()
}

// LinkedAccount is the LinkedAccount schema.
type LinkedAccount struct {
	ID           string     `json:"id"`
	AccountID    string     `json:"accountId"`
	AccountLabel *string    `json:"accountLabel"`
	Usable       bool       `json:"usable"`
	CreatedAt    httpx.Time `json:"createdAt"`
}

// PendingOAuthLink is the PendingOAuthLink schema.
type PendingOAuthLink struct {
	AccountLabel *string `json:"accountLabel"`
}

// ListLinkedAccounts returns the user's linked OIDC identities, oldest
// first, whether or not the provider is enabled (listMyLinkedAccounts).
func (s *Service) ListLinkedAccounts(ctx context.Context, userID string) ([]LinkedAccount, error) {
	methods := s.currentSignInMethods()
	return db.Collect(ctx, s.pool, func(row pgx.CollectableRow) (LinkedAccount, error) {
		var account LinkedAccount
		var issuer *string
		var uidClaim string
		err := row.Scan(&account.ID, &account.AccountID, &account.AccountLabel, &issuer, &uidClaim, &account.CreatedAt)
		account.Usable = issuer != nil && uidClaim == methods.OIDCUIDClaim && matchIssuer(methods, *issuer) != oidc.IssuerDiffers
		return account, err
	}, `select id, provider_account_id, account_label, issuer, uid_claim, created_at from auth_account
		where user_id = $1 and provider_id = $2 order by created_at`, userID, oidc.ProviderID)
}

type linkedAccountRow struct {
	ID     string
	UserID string
}

func findLinkedAccount(ctx context.Context, q db.Querier, profile OAuthProfile) (*linkedAccountRow, error) {
	var row linkedAccountRow
	err := q.QueryRow(ctx,
		`select id, user_id from auth_account
		 where provider_id = $1 and issuer = $2 and uid_claim = $3 and provider_account_id = $4`,
		oidc.ProviderID, profile.Issuer, profile.UIDClaim, profile.ProviderAccountID,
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

// A competing sign-up or link may claim the identity after the lookup.
func insertLinkedAccount(ctx context.Context, q db.Querier, userID string, profile OAuthProfile) error {
	tag, err := q.Exec(ctx, `
		insert into auth_account (user_id, provider_id, issuer, uid_claim, provider_account_id, account_label)
		values ($1, $2, $3, $4, $5, $6)
		on conflict (provider_id, issuer, uid_claim, provider_account_id) do nothing`,
		userID, oidc.ProviderID, profile.Issuer, profile.UIDClaim, profile.ProviderAccountID, profile.UsernameHint)
	if err == nil && tag.RowsAffected() == 0 {
		return httpx.BadRequest(oauthLinkedElsewhere)
	}
	return err
}

// OIDCManaged reports what OIDC sign-ins set on each of these users, so
// nobody edits it here; a user without anything managed is left out. It
// follows the links the configured provider can sign in: an identity from
// another issuer never syncs again.
func (s *Service) OIDCManaged(ctx context.Context, userIDs ...string) (map[string]OIDCManagedProfile, error) {
	provider := s.settings.OIDC()
	if !provider.ManageUsernames && !provider.ManageGroups && !provider.ManageQuotas {
		return nil, nil
	}
	links, err := usableLinks(ctx, s.pool, s.currentSignInMethods(), userIDs)
	if err != nil {
		return nil, err
	}
	managed := make(map[string]OIDCManagedProfile, len(links))
	for _, link := range links {
		managed[link.UserID] = OIDCManagedProfile{
			// A provider that sends no usable username claim hands the
			// username back to the user.
			Username: managed[link.UserID].Username || provider.ManageUsernames && UsernameFromHint(link.Label) != "",
			Groups:   provider.ManageGroups,
			Quota:    provider.ManageQuotas,
		}
	}
	return managed, nil
}

// OIDCManagesGroups reports whether OIDC sign-ins set the permission groups
// of linked users.
func (s *Service) OIDCManagesGroups() bool {
	return s.settings.OIDCUsable() && s.settings.OIDC().ManageGroups
}

// OIDCManagesQuotas reports whether OIDC sign-ins sync linked users' per-user
// storage quota override from the quota claim.
func (s *Service) OIDCManagesQuotas() bool {
	return s.settings.OIDCUsable() && s.settings.OIDC().ManageQuotas
}

// createOAuthUser creates the user, assigns its initial groups, and links its
// provider identity in the same transaction, so a link conflict rolls the user
// back too.
func (s *Service) createOAuthUser(ctx context.Context, tx pgx.Tx, profile OAuthProfile, firstAdmin bool) (string, error) {
	username, err := GenerateUniqueUsername(ctx, tx, profile.UsernameHint)
	if err != nil {
		return "", err
	}
	quota := storage.InheritQuotaRule()
	if !profile.StorageQuotaInvalid {
		quota = profile.quotaOverride()
	}
	var id string
	err = tx.QueryRow(ctx,
		`insert into "user" (username, storage_quota_mode, storage_quota_bytes) values ($1, $2, $3) returning id`,
		username, quota.Mode, quota.Bytes,
	).Scan(&id)
	if err != nil {
		return "", err
	}
	if firstAdmin {
		if err := assignGroupBySlug(ctx, tx, id, GroupAdminSlug); err != nil {
			return "", err
		}
	} else {
		groupIDs, _, err := oidcGroupsOrDefault(ctx, tx, profile.Groups)
		if err != nil {
			return "", err
		}
		if err := replaceUserGroups(ctx, tx, id, groupIDs); err != nil {
			return "", err
		}
	}
	return id, insertLinkedAccount(ctx, tx, id, profile)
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
		return s.createOAuthUser(ctx, tx, profile, false)
	})
	if err != nil {
		return "", err
	}
	s.syncOAuthAvatar(ctx, userID, profile)
	return userID, nil
}

// CreateFirstAdminForOAuth creates the first admin for an OIDC identity and
// finishes setup. The caller checked that the groups claim marks it as an
// admin; sign-up being off does not apply.
func (s *Service) CreateFirstAdminForOAuth(ctx context.Context, profile OAuthProfile) (string, error) {
	if err := validateProfile(profile); err != nil {
		return "", err
	}
	var userID string
	err := s.createFirstAdmin(ctx, func(tx pgx.Tx) error {
		var err error
		userID, err = s.createOAuthUser(ctx, tx, profile, true)
		return err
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
// linked to another user, 401 when the browser session sessionID has ended.
// The caller checked that the provider is usable and the session is the one
// that started the link.
func (s *Service) LinkOAuthAccount(ctx context.Context, userID, sessionID string, profile OAuthProfile) error {
	if err := validateProfile(profile); err != nil {
		return err
	}
	var existing *linkedAccountRow
	err := s.credentialTx(ctx, userID, sessionID, func(tx pgx.Tx) (err error) {
		existing, err = findLinkedAccount(ctx, tx, profile)
		if err != nil || existing != nil {
			return err
		}
		return insertLinkedAccount(ctx, tx, userID, profile)
	})
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.UserID != userID {
			return httpx.BadRequest(oauthLinkedElsewhere)
		}
		if err := s.updateLinkedAccount(ctx, existing.ID, profile); err != nil {
			return err
		}
	} else {
		if err := s.syncOAuthUserGroups(ctx, userID, profile); err != nil {
			return err
		}
		if err := s.syncOAuthUserQuota(ctx, userID, profile); err != nil {
			return err
		}
	}
	s.syncOAuthProfile(ctx, userID, profile)
	return nil
}

// OAuthResolution is how a sign-in identity maps to an account.
type OAuthResolution string

const (
	OAuthMatched OAuthResolution = "matched"
	OAuthCreated OAuthResolution = "created"
	// A username match needs proof of ownership before linking.
	OAuthLinkRequired OAuthResolution = "link-required"
	OAuthFirstAdmin   OAuthResolution = "first-admin"
)

// resolveSignInUser finds or creates the account for a sign-in identity.
// A linked identity syncs its label, role, managed username and avatar.
func (s *Service) resolveSignInUser(ctx context.Context, profile OAuthProfile) (OAuthResolution, string, error) {
	if s.SetupRequired() {
		_, isAdmin, err := matchOIDCGroups(ctx, s.pool, profile.Groups)
		if err != nil {
			return "", "", err
		}
		if !isAdmin {
			s.log.Warn("refused an OIDC sign-in during setup: its " + s.settings.OIDC().GroupsClaim +
				" claim does not grant admin")
			return "", "", httpx.BadRequest(setupAdminClaimRequired)
		}
		id, err := s.CreateFirstAdminForOAuth(ctx, profile)
		return OAuthFirstAdmin, id, err
	}
	existing, err := findLinkedAccount(ctx, s.pool, profile)
	if err != nil {
		return "", "", err
	}
	if existing != nil {
		if err := s.updateLinkedAccount(ctx, existing.ID, profile); err != nil {
			return "", "", err
		}
		if err := s.syncOAuthUserGroups(ctx, existing.UserID, profile); err != nil {
			return "", "", err
		}
		if err := s.syncOAuthUserQuota(ctx, existing.UserID, profile); err != nil {
			return "", "", err
		}
		s.syncOAuthProfile(ctx, existing.UserID, profile)
		return OAuthMatched, existing.UserID, nil
	}

	// Linking on the claim alone would hand the local account to whoever
	// controls that claim at the provider, so the user proves they own it
	// by signing in first.
	match, err := findUserIDByUsernameHint(ctx, s.pool, profile.UsernameHint)
	if err != nil {
		return "", "", err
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
	// funkbild_oauth_pending_link cookie. The handler sets it and sends the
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
	kind, userID, err := s.resolveSignInUser(ctx, profile)
	if err != nil {
		return nil, err
	}
	switch kind {
	case OAuthFirstAdmin:
		s.log.Info("OIDC sign-in created admin", "user", userID)
	case OAuthLinkRequired:
		s.log.Info("OIDC sign-in matched an existing username; asking to link", "user", userID)
		token, err := s.SavePendingOAuthLink(ctx, callbackURL, profile)
		if err != nil {
			return nil, err
		}
		return &OAuthSignInResult{Kind: kind, UserID: userID, PendingToken: token}, nil
	default:
		s.log.Info("OIDC sign-in "+string(kind)+" user", "user", userID)
	}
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
	if s.settings.OIDCUsable() && s.settings.OIDC().ManageUsernames {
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
	} else {
		s.InvalidateUserSessions(userID)
	}
}

// syncOAuthUserGroups applies the groups claim when manageGroups is on, under
// the admin-access lock. A claim that names no group here leaves the user in
// the default groups, as a new account would be; a provider that sends no
// claim at all changes nothing. A demotion that would leave no full admin
// able to sign in is skipped and logged.
func (s *Service) syncOAuthUserGroups(ctx context.Context, userID string, profile OAuthProfile) error {
	if !s.OIDCManagesGroups() || profile.Groups == nil {
		return nil
	}
	var skipped error
	err := s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `select status from "user" where id = $1 for update`, userID).Scan(&status)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		matched, nextIsAdmin, err := oidcGroupsOrDefault(ctx, tx, profile.Groups)
		if err != nil {
			return err
		}
		currentIDs, err := userGroupIDs(ctx, tx, userID)
		if err != nil {
			return err
		}
		if slices.Equal(currentIDs, matched) {
			return nil
		}
		_, currentPerms, err := s.UserGroups(ctx, tx, userID)
		if err != nil {
			return err
		}
		if currentPerms.IsAdmin() && status == StatusActive && !nextIsAdmin {
			if err := s.assertCanRemoveAdmin(ctx, tx, userID); err != nil {
				if isLastAdminSignIn(err) {
					skipped = err
					return nil
				}
				return err
			}
		}
		return replaceUserGroups(ctx, tx, userID, matched)
	})
	if skipped != nil {
		s.log.Warn("skipped OAuth group demotion", "user", userID, "err", skipped)
	}
	if err == nil {
		s.InvalidateUserSessions(userID)
	}
	return err
}

// syncOAuthUserQuota applies the quota claim to the user's per-user quota
// override when manageQuotas is on. A valid claim (GiB or "unlimited") sets
// the override so it takes precedence over group quotas; an absent or blank
// claim resets the override to inherit so group quotas apply; an invalid
// non-empty claim is logged and leaves the current override untouched.
func (s *Service) syncOAuthUserQuota(ctx context.Context, userID string, profile OAuthProfile) error {
	if !s.OIDCManagesQuotas() {
		return nil
	}
	if profile.StorageQuotaInvalid {
		s.log.Warn("kept storage quota override: OIDC quota claim is invalid", "user", userID)
		return nil
	}
	next := profile.quotaOverride()
	var changed bool
	err := db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		var cur storage.QuotaRule
		err := tx.QueryRow(ctx,
			`select storage_quota_mode, storage_quota_bytes from "user" where id = $1 for update`,
			userID,
		).Scan(&cur.Mode, &cur.Bytes)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if cur.Equal(next) {
			return nil
		}
		_, err = tx.Exec(ctx,
			`update "user" set storage_quota_mode = $2, storage_quota_bytes = $3, updated_at = $4 where id = $1`,
			userID, next.Mode, next.Bytes, s.now(),
		)
		if err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err == nil && changed {
		s.InvalidateUserSessions(userID)
	}
	return err
}

func validateProfile(profile OAuthProfile) error {
	if profile.Issuer == "" {
		return httpx.BadRequest("OAuth profile is missing an issuer.")
	}
	if profile.UIDClaim == "" || profile.ProviderAccountID == "" {
		return httpx.BadRequest("OAuth profile is missing a subject.")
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
	if validateProfile(*payload.Profile) != nil {
		return "", nil
	}
	return payload.CallbackURL, payload.Profile
}

// SavePendingOAuthLink keeps a verified sign-in identity whose username claim
// named an existing account, for ten minutes, and returns the token for the
// funkbild_oauth_pending_link cookie. The HttpOnly cookie ties it to the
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
func (s *Service) LinkPendingOAuth(ctx context.Context, token, userID, sessionID string) (string, error) {
	callbackURL, profile, err := s.consumePendingOAuthLink(ctx, token)
	if err != nil {
		return "", s.oauthFailure("link", err)
	}
	// Single sign-on may have been turned off since the callback.
	if !s.settings.OIDCUsable() {
		return "", OAuthDisabled()
	}
	if err := s.LinkOAuthAccount(ctx, userID, sessionID, *profile); err != nil {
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
