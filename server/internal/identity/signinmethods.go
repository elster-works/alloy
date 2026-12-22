package identity

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// currentSignInMethods is the sign-in state as configured now.
func (s *Service) currentSignInMethods() config.SignInMethods {
	return config.SignInMethods{
		PasskeyEnabled: s.settings.PasskeyEnabled(),
		OIDCUsable:     s.settings.OIDCUsable(),
	}
}

// hasAdminSignInMethod reports whether an active full admin (holding both
// instance:manage and users:manage), other than excludeUserID when given,
// could sign in under methods: they have a passkey while passkeys are on,
// or a linked OIDC account while the provider is usable.
func hasAdminSignInMethod(ctx context.Context, q db.Querier, methods config.SignInMethods, excludeUserID string) (bool, error) {
	if !methods.PasskeyEnabled && !methods.OIDCUsable {
		return false, nil
	}
	var ok bool
	err := q.QueryRow(ctx,
		`select exists (
		   select 1 from "user" u
		   where u.status = 'active'
		     and exists (
		       select 1 from user_group ug
		       join permission_group g on g.id = ug.group_id
		       where ug.user_id = u.id and 'instance:manage' = any(g.permissions)
		     )
		     and exists (
		       select 1 from user_group ug
		       join permission_group g on g.id = ug.group_id
		       where ug.user_id = u.id and 'users:manage' = any(g.permissions)
		     )
		     and ($1::uuid is null or u.id <> $1::uuid)
		     and (($2 and exists (select 1 from user_passkey p where p.user_id = u.id))
		       or ($3 and exists (select 1 from auth_account a
		                          where a.user_id = u.id and a.provider_id = $4)))
		 )`,
		db.NullIfEmpty(excludeUserID), methods.PasskeyEnabled, methods.OIDCUsable, oidcProviderID,
	).Scan(&ok)
	return ok, err
}

// assertCanRemoveAdmin refuses with LastAdminSignIn when target is an
// active full admin and no other active full admin keeps a usable sign-in
// method. The caller holds the admin-access lock.
func (s *Service) assertCanRemoveAdmin(ctx context.Context, tx pgx.Tx, targetUserID string) error {
	var isActiveAdmin bool
	err := tx.QueryRow(ctx,
		`select exists (
		   select 1 from "user" u
		   where u.id = $1 and u.status = 'active'
		     and exists (
		       select 1 from user_group ug
		       join permission_group g on g.id = ug.group_id
		       where ug.user_id = u.id and 'instance:manage' = any(g.permissions)
		     )
		     and exists (
		       select 1 from user_group ug
		       join permission_group g on g.id = ug.group_id
		       where ug.user_id = u.id and 'users:manage' = any(g.permissions)
		     )
		 )`,
		targetUserID,
	).Scan(&isActiveAdmin)
	if err != nil || !isActiveAdmin {
		return err
	}
	ok, err := hasAdminSignInMethod(ctx, tx, s.currentSignInMethods(), targetUserID)
	if err != nil {
		return err
	}
	if !ok {
		return LastAdminSignIn()
	}
	return nil
}

// LockoutCheck refuses a configuration that leaves no active admin able to sign in.
func (s *Service) LockoutCheck(ctx context.Context, next config.SignInMethods) error {
	ok, err := hasAdminSignInMethod(ctx, s.pool, next, "")
	if err != nil {
		return err
	}
	if !ok {
		return config.AdminSignInMethodRequired()
	}
	return nil
}

// CheckSignInConfig is the startup safety check: once setup is complete,
// the configuration must leave a sign-in method and an active admin who can
// use it. The server refuses to start otherwise.
func (s *Service) CheckSignInConfig(ctx context.Context) error {
	if !s.settings.SetupComplete() {
		return nil
	}
	methods := s.currentSignInMethods()
	if !methods.PasskeyEnabled && !methods.OIDCUsable {
		return config.SignInMethodRequired()
	}
	return s.LockoutCheck(ctx, methods)
}

// userHasOtherSignInMethod reports whether the user keeps a usable sign-in
// method without the passkey excludePasskeyID or the linked account
// excludeAccountID: another passkey while passkeys are on, or another linked
// OIDC account while the provider is usable.
func (s *Service) userHasOtherSignInMethod(ctx context.Context, q db.Querier, userID, excludePasskeyID, excludeAccountID string) (bool, error) {
	methods := s.currentSignInMethods()
	if !methods.PasskeyEnabled && !methods.OIDCUsable {
		return false, nil
	}
	var ok bool
	err := q.QueryRow(ctx,
		`select ($2 and exists (select 1 from user_passkey
		                         where user_id = $1 and id::text is distinct from $3))
		     or ($4 and exists (select 1 from auth_account
		                         where user_id = $1 and provider_id = $6
		                           and provider_account_id is distinct from $5))`,
		userID, methods.PasskeyEnabled, db.NullIfEmpty(excludePasskeyID),
		methods.OIDCUsable, db.NullIfEmpty(excludeAccountID), oidcProviderID,
	).Scan(&ok)
	return ok, err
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
func (s *Service) removeSignInMethod(ctx context.Context, userID, excludePasskeyID, excludeAccountID, lastMethodMessage, notFoundMessage string, remove func(tx pgx.Tx) (bool, error)) error {
	return s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		if err := lockUserSignInMethods(ctx, tx, userID); err != nil {
			return err
		}
		ok, err := s.userHasOtherSignInMethod(ctx, tx, userID, excludePasskeyID, excludeAccountID)
		if err != nil {
			return err
		}
		if !ok {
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

// UnlinkOAuthAccount removes the user's linked OIDC identity with this
// provider account id (unlinkMyAccount) unless it is their last usable
// sign-in method (last_sign_in_method). An unknown id is a 404.
func (s *Service) UnlinkOAuthAccount(ctx context.Context, userID, providerAccountID string) error {
	return s.removeSignInMethod(ctx, userID, "", providerAccountID,
		"Add another sign-in method before unlinking this account.", "",
		func(tx pgx.Tx) (bool, error) {
			tag, err := tx.Exec(ctx,
				`delete from auth_account where user_id = $1 and provider_id = $2 and provider_account_id = $3`,
				userID, oidcProviderID, providerAccountID)
			return tag.RowsAffected() > 0, err
		})
}

func isLastAdminSignIn(err error) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Code == "last_admin_sign_in"
}
