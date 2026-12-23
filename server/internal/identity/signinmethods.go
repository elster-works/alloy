package identity

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/oidc"
)

const activeFullAdminCondition = `u.status = 'active'
  and exists (
    select 1 from user_group ug
    join permission_group g on g.id = ug.group_id
    where ug.user_id = u.id and 'instance:manage' = any(g.permissions)
  )
  and exists (
    select 1 from user_group ug
    join permission_group g on g.id = ug.group_id
    where ug.user_id = u.id and 'users:manage' = any(g.permissions)
  )`

// currentSignInMethods is the sign-in state as configured now.
func (s *Service) currentSignInMethods() config.SignInMethods {
	return config.NewSignInMethods(s.settings.PasskeyEnabled(), s.settings.OIDCUsable(), s.settings.OIDC())
}

// matchIssuer says whether the configured provider can sign in an identity
// that issuer vouched for.
func matchIssuer(methods config.SignInMethods, issuer string) oidc.IssuerMatch {
	if !methods.OIDCUsable {
		return oidc.IssuerDiffers
	}
	return oidc.MatchIssuer(methods.OIDCIssuerURL, methods.OIDCAuthorizationURL, issuer)
}

type oidcLink struct {
	ID     string
	UserID string
	Issuer string
	Label  *string
}

// usableLinks returns the links of these users except those the configured
// provider certainly cannot sign in.
func usableLinks(ctx context.Context, q db.Querier, methods config.SignInMethods, userIDs []string) ([]oidcLink, error) {
	if !methods.OIDCUsable {
		return nil, nil
	}
	links, err := db.Collect(ctx, q, pgx.RowToStructByPos[oidcLink],
		`select id, user_id, issuer, account_label from auth_account
		 where user_id = any($1::uuid[]) and provider_id = $2 and uid_claim = $3`,
		userIDs, oidc.ProviderID, methods.OIDCUIDClaim)
	return slices.DeleteFunc(links, func(link oidcLink) bool {
		return matchIssuer(methods, link.Issuer) == oidc.IssuerDiffers
	}), err
}

// signInWays is how one user, or any one admin, can sign in.
type signInWays struct {
	// certain: a passkey, or a link the settings show to work.
	certain bool
	// maybe lists the issuers of links that only the provider's discovery
	// document could confirm.
	maybe []string
}

func (w *signInWays) addIssuer(methods config.SignInMethods, issuer string) {
	switch matchIssuer(methods, issuer) {
	case oidc.IssuerMatches:
		w.certain = true
	case oidc.IssuerUnknown:
		w.maybe = append(w.maybe, issuer)
	}
}

// keptBy reports whether after still lets someone sign in. Where the settings
// cannot name the provider's issuer, it has to hold for every issuer that
// worked before.
func (w signInWays) keptBy(after signInWays) bool {
	if after.certain {
		return true
	}
	return !w.certain && len(after.maybe) > 0 && !slices.ContainsFunc(w.maybe, func(issuer string) bool {
		return !slices.Contains(after.maybe, issuer)
	})
}

type adminLink struct {
	UserID   string
	Issuer   string
	UIDClaim string
}

type adminCredentials struct {
	passkeyUsers []string
	links        []adminLink
}

func loadAdminCredentials(ctx context.Context, q db.Querier) (adminCredentials, error) {
	var creds adminCredentials
	var err error
	creds.passkeyUsers, err = db.Collect(ctx, q, pgx.RowTo[string],
		`select distinct u.id from "user" u
		 join user_passkey p on p.user_id = u.id
		 where `+activeFullAdminCondition)
	if err != nil {
		return creds, err
	}
	creds.links, err = db.Collect(ctx, q, pgx.RowToStructByPos[adminLink],
		`select distinct u.id, a.issuer, a.uid_claim from "user" u
		 join auth_account a on a.user_id = u.id
		 where a.provider_id = $1 and `+activeFullAdminCondition,
		oidc.ProviderID)
	return creds, err
}

func (c adminCredentials) ways(methods config.SignInMethods, excludeUserID string) signInWays {
	var ways signInWays
	if methods.PasskeyEnabled {
		ways.certain = slices.ContainsFunc(c.passkeyUsers, func(id string) bool { return id != excludeUserID })
	}
	if methods.OIDCUsable {
		for _, link := range c.links {
			if link.UserID != excludeUserID && link.UIDClaim == methods.OIDCUIDClaim {
				ways.addIssuer(methods, link.Issuer)
			}
		}
	}
	return ways
}

// adminSignInWays returns how active full admins (holding both
// instance:manage and users:manage), other than excludeUserID when given,
// could sign in under methods.
func adminSignInWays(ctx context.Context, q db.Querier, methods config.SignInMethods, excludeUserID string) (signInWays, error) {
	creds, err := loadAdminCredentials(ctx, q)
	if err != nil {
		return signInWays{}, err
	}
	return creds.ways(methods, excludeUserID), nil
}

// assertCanRemoveAdmin refuses with LastAdminSignIn when target is an
// active full admin and no other active full admin keeps a usable sign-in
// method. The caller holds the admin-access lock.
func (s *Service) assertCanRemoveAdmin(ctx context.Context, tx pgx.Tx, targetUserID string) error {
	var isActiveAdmin bool
	err := tx.QueryRow(ctx,
		`select exists (select 1 from "user" u where u.id = $1 and `+activeFullAdminCondition+`)`,
		targetUserID,
	).Scan(&isActiveAdmin)
	if err != nil || !isActiveAdmin {
		return err
	}
	creds, err := loadAdminCredentials(ctx, tx)
	if err != nil {
		return err
	}
	methods := s.currentSignInMethods()
	if !creds.ways(methods, "").keptBy(creds.ways(methods, targetUserID)) {
		return LastAdminSignIn()
	}
	return nil
}

// assertAdminSignInKept refuses with LastAdminSignIn when no active full
// admin, other than excludeUserID when given, keeps the ways to sign in that
// admins had before a change. The caller holds the admin-access lock.
func (s *Service) assertAdminSignInKept(ctx context.Context, tx pgx.Tx, before signInWays, excludeUserID string) error {
	after, err := adminSignInWays(ctx, tx, s.currentSignInMethods(), excludeUserID)
	if err != nil {
		return err
	}
	if !before.keptBy(after) {
		return LastAdminSignIn()
	}
	return nil
}

// LockoutCheck refuses a configuration that leaves no active admin able to sign in.
func (s *Service) LockoutCheck(ctx context.Context, next config.SignInMethods) error {
	creds, err := loadAdminCredentials(ctx, s.pool)
	if err != nil {
		return err
	}
	current := s.currentSignInMethods()
	before := creds.ways(current, "")
	current.PasskeyEnabled = next.PasskeyEnabled
	if next != current {
		// What was open about the old provider says nothing about the new
		// one, so a link has to work with it for certain.
		before.certain = true
	}
	if !before.keptBy(creds.ways(next, "")) {
		return config.AdminSignInMethodRequired()
	}
	return nil
}

// CheckSignInConfig is the startup safety check: once setup is complete,
// the configuration must leave a sign-in method and an active admin who can
// use it. The server refuses to start otherwise. It does start when only the
// provider's discovery document could tell whether an admin's link works.
func (s *Service) CheckSignInConfig(ctx context.Context) error {
	if !s.settings.SetupComplete() {
		return nil
	}
	methods := s.currentSignInMethods()
	if !methods.PasskeyEnabled && !methods.OIDCUsable {
		return config.SignInMethodRequired()
	}
	ways, err := adminSignInWays(ctx, s.pool, methods, "")
	if err != nil {
		return err
	}
	if !ways.certain && len(ways.maybe) == 0 {
		return config.AdminSignInMethodRequired()
	}
	return nil
}

type userLink struct {
	ID     string
	Issuer string
}

// credentialTx runs create, which stores a way to sign in or recover the
// account, unless the browser session that asked for it ended in the
// meantime. A sign-out or recovery that came first then wins.
func (s *Service) credentialTx(ctx context.Context, userID, sessionID string, create func(tx pgx.Tx) error) error {
	return db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUserSignInMethods(ctx, tx, userID); err != nil {
			return err
		}
		err := auth.HoldWebSession(ctx, tx, userID, sessionID)
		if errors.Is(err, auth.ErrSessionEnded) {
			return httpx.Unauthorized()
		}
		if err != nil {
			return err
		}
		return create(tx)
	})
}

// lockUserSignInMethods locks the user row, which serialises every change to
// that user's sign-in methods.
func lockUserSignInMethods(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `select id from "user" where id = $1 for update`, userID)
	return err
}

// removeSignInMethod runs remove (which reports whether it deleted
// anything) unless the user would be left without a usable sign-in method.
// The check runs before the existence check, so a caller with no other
// method is refused even for an unknown id.
func (s *Service) removeSignInMethod(ctx context.Context, userID, excludePasskeyID, excludeLinkID, lastMethodMessage, notFoundMessage string, remove func(tx pgx.Tx) (bool, error)) error {
	return s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		if err := lockUserSignInMethods(ctx, tx, userID); err != nil {
			return err
		}
		methods := s.currentSignInMethods()
		var passkeyIDs []string
		if methods.PasskeyEnabled {
			var err error
			passkeyIDs, err = db.Collect(ctx, tx, pgx.RowTo[string],
				`select id from user_passkey where user_id = $1`, userID)
			if err != nil {
				return err
			}
		}
		var links []userLink
		if methods.OIDCUsable {
			var err error
			links, err = db.Collect(ctx, tx, pgx.RowToStructByPos[userLink],
				`select id, issuer from auth_account
				 where user_id = $1 and provider_id = $2 and uid_claim = $3`,
				userID, oidc.ProviderID, methods.OIDCUIDClaim)
			if err != nil {
				return err
			}
		}
		ways := func(skipPasskey, skipLink string) signInWays {
			var w signInWays
			w.certain = slices.ContainsFunc(passkeyIDs, func(id string) bool { return id != skipPasskey })
			for _, link := range links {
				if link.ID != skipLink {
					w.addIssuer(methods, link.Issuer)
				}
			}
			return w
		}
		if !ways("", "").keptBy(ways(excludePasskeyID, excludeLinkID)) {
			return lastSignInMethod(lastMethodMessage)
		}
		deleted, err := remove(tx)
		if err != nil {
			return err
		}
		if !deleted {
			if notFoundMessage == "" {
				return httpx.NotFound()
			}
			return httpx.NotFound(notFoundMessage)
		}
		return nil
	})
}

// DeletePasskey removes one of the user's passkeys (deleteMyPasskey) unless
// it is their last usable sign-in method (last_sign_in_method). An id that
// does not exist or belongs to someone else is a 404.
func (s *Service) DeletePasskey(ctx context.Context, userID, passkeyID string) error {
	return s.removeSignInMethod(ctx, userID, passkeyID, "",
		"Add another sign-in method before removing this passkey.", "Passkey not found.",
		func(tx pgx.Tx) (bool, error) {
			if !httpx.IsUUID(passkeyID) {
				return false, nil
			}
			tag, err := tx.Exec(ctx, `delete from user_passkey where id = $1 and user_id = $2`, passkeyID, userID)
			return tag.RowsAffected() > 0, err
		})
}

// UnlinkOAuthAccount removes one of the user's linked OIDC identities by the
// link's id (unlinkMyAccount), since two issuers may use one subject. It
// refuses when the user would keep no usable sign-in method
// (last_sign_in_method). An unknown id is a 404.
func (s *Service) UnlinkOAuthAccount(ctx context.Context, userID, linkID string) error {
	return s.removeSignInMethod(ctx, userID, "", linkID,
		"Add another sign-in method before unlinking this account.", "",
		func(tx pgx.Tx) (bool, error) {
			if !httpx.IsUUID(linkID) {
				return false, nil
			}
			tag, err := tx.Exec(ctx, `delete from auth_account where id = $1 and user_id = $2`, linkID, userID)
			return tag.RowsAffected() > 0, err
		})
}

func isLastAdminSignIn(err error) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Code == "last_admin_sign_in"
}
