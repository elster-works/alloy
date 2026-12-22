package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// DisableSource says who disables an account. An administrator's disable is
// a suspension the owner cannot undo; the owner's own disable is not.
type DisableSource int

const (
	DisabledBySelf DisableSource = iota
	DisabledByAdministrator
)

// SignInState is what a sign-in to an account leads to.
type SignInState int

const (
	SignInActive SignInState = iota
	// SignInBanned: an administrator suspended the account.
	SignInBanned
	// SignInReactivationRequired: the owner disabled it and may reactivate.
	SignInReactivationRequired
)

// AccountState is the stored state of an account.
type AccountState struct {
	Status           string
	DisabledAt       *time.Time
	AdminSuspendedAt *time.Time
}

func stateOf(u *auth.User) AccountState {
	return AccountState{Status: u.Status, DisabledAt: u.DisabledAt, AdminSuspendedAt: u.AdminSuspendedAt}
}

// SignInState says what a sign-in to an account in this state leads to.
func (a AccountState) SignInState() SignInState {
	if a.Status == StatusActive {
		return SignInActive
	}
	if a.AdminSuspendedAt != nil {
		return SignInBanned
	}
	return SignInReactivationRequired
}

func (a AccountState) disabled(source DisableSource, now time.Time) AccountState {
	next := AccountState{Status: StatusDisabled, DisabledAt: a.DisabledAt, AdminSuspendedAt: a.AdminSuspendedAt}
	if source == DisabledByAdministrator {
		next.DisabledAt = &now
		if next.AdminSuspendedAt == nil {
			next.AdminSuspendedAt = &now
		}
	} else if next.DisabledAt == nil {
		next.DisabledAt = &now
	}
	return next
}

func activeState() AccountState { return AccountState{Status: StatusActive} }

// lockedAccount is the account row as locked for a state change.
type lockedAccount struct {
	Deleting bool
	AccountState
}

// lockAccountState locks the account row and reads its state; nil when it
// does not exist.
func lockAccountState(ctx context.Context, tx pgx.Tx, userID string) (*lockedAccount, error) {
	if !httpx.IsUUID(userID) {
		return nil, nil
	}
	var row lockedAccount
	err := tx.QueryRow(ctx,
		`select status, disabled_at, admin_suspended_at, deletion_requested_at is not null from "user" where id = $1 for update`, userID,
	).Scan(&row.Status, &row.DisabledAt, &row.AdminSuspendedAt, &row.Deleting)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func writeAccountState(ctx context.Context, tx pgx.Tx, userID string, state AccountState, now time.Time) error {
	_, err := tx.Exec(ctx,
		`update "user" set status = $2, disabled_at = $3, admin_suspended_at = $4, updated_at = $5 where id = $1`,
		userID, state.Status, state.DisabledAt, state.AdminSuspendedAt, now)
	return err
}

// DisableUser disables an account, as its owner or an administrator. It
// refuses with LastAdminSignIn when the account is an active admin and no
// other active admin keeps a usable sign-in method. Every session and API
// token of the account ends in the same transaction. found is false when the
// account does not exist.
func (s *Service) DisableUser(ctx context.Context, userID string, source DisableSource) (disabledAt time.Time, found bool, err error) {
	return s.disable(ctx, userID, source, false)
}

// BeginDeletion disables the account, records the irreversible deletion
// request and ends every session and API token, as DisableUser does.
func (s *Service) BeginDeletion(ctx context.Context, userID string, source DisableSource) (bool, error) {
	_, found, err := s.disable(ctx, userID, source, true)
	return found, err
}

// InvalidateUserSessions drops any cached sessions for userID after a user
// mutation (profile, role, status, quota, avatar, banner, or session revoke).
func (s *Service) InvalidateUserSessions(userID string) {
	if s.sessions != nil {
		s.sessions.InvalidateUser(userID)
	}
}

func (s *Service) disable(ctx context.Context, userID string, source DisableSource, deleting bool) (disabledAt time.Time, found bool, err error) {
	err = s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		row, err := lockAccountState(ctx, tx, userID)
		if err != nil || row == nil {
			return err
		}
		found = true
		if row.Status == StatusActive {
			if err := s.assertCanRemoveAdmin(ctx, tx, userID); err != nil {
				return err
			}
		}
		now := s.now()
		next := row.disabled(source, now)
		disabledAt = *next.DisabledAt
		if err := writeAccountState(ctx, tx, userID, next, now); err != nil {
			return err
		}
		if deleting && !row.Deleting {
			if _, err := tx.Exec(ctx, `update "user" set deletion_requested_at = $2 where id = $1`, userID, now); err != nil {
				return err
			}
		}
		// Sign-in and token creation lock the same row, so neither can add a
		// credential that outlives this.
		return auth.DeleteAllForUser(ctx, tx, userID)
	})
	// Without looking at err: a commit may go through although its answer was
	// lost.
	if found {
		s.InvalidateUserSessions(userID)
	}
	return disabledAt, found, err
}

// DisableSelf is disableMe: the owner disables their account and every
// session of it ends, the current one included. The handler clears the
// session cookies and answers {disabledAt}.
func (s *Service) DisableSelf(ctx context.Context, userID string) (time.Time, error) {
	disabledAt, found, err := s.DisableUser(ctx, userID, DisabledBySelf)
	if err != nil {
		return time.Time{}, err
	}
	if !found {
		disabledAt = s.now()
	}
	return disabledAt, nil
}

// AdminUserPatch is the updateAdminUser body after validation. Nil fields
// are left alone.
type AdminUserPatch struct {
	// ActorPerms is the caller's effective permissions for anti-escalation
	// checks. Zero skips the actor check (used by internal tests).
	ActorPerms auth.PermSet
	// GroupIDs replaces the user's permission group memberships when non-nil.
	GroupIDs *[]string
	Status   *string
	// StorageQuotaOverride replaces the user's quota override rule when non-nil.
	StorageQuotaOverride *storage.QuotaRule
}

// DefaultStorageQuotaBytes returns the instance-wide fallback quota (nil = unlimited).
func (s *Service) DefaultStorageQuotaBytes() *int64 {
	return s.settings.Limits().DefaultStorageQuotaBytes
}

// EffectiveStorageQuota resolves u's effective storage quota in bytes
// (nil = unlimited): user override > most generous group > instance default.
func (s *Service) EffectiveStorageQuota(ctx context.Context, u *auth.User) (*int64, error) {
	rule := storage.QuotaRule{Mode: u.StorageQuotaMode, Bytes: u.StorageQuotaBytes}
	return storage.EffectiveQuota(ctx, s.pool, u.ID, rule, s.DefaultStorageQuotaBytes())
}

// CanManageUser reports whether an actor with actorPerms may perform
// administrative actions on targetUserID (target's permissions must be a subset
// of actorPerms). Returns (found, allowed, err).
func (s *Service) CanManageUser(ctx context.Context, actorPerms auth.PermSet, targetUserID string) (bool, bool, error) {
	if !httpx.IsUUID(targetUserID) {
		return false, false, nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `select exists (select 1 from "user" where id = $1)`, targetUserID).Scan(&exists); err != nil || !exists {
		return false, false, err
	}
	_, targetPerms, err := s.UserGroups(ctx, s.pool, targetUserID)
	if err != nil {
		return true, false, err
	}
	return true, actorPerms.Contains(targetPerms), nil
}

// UpdateUserAsAdmin applies an administrator's group, status and quota
// changes in one transaction with the account row locked, under the
// admin-access lock. Demoting or disabling an active full admin is refused
// with LastAdminSignIn unless another active full admin keeps a usable sign-in
// method. Disabling is a suspension, and every session and API token of the
// user ends with it. found is false when the account does not exist.
//
// During deletion, other changes may proceed but reactivation must fail.
func (s *Service) UpdateUserAsAdmin(ctx context.Context, userID string, patch AdminUserPatch) (found bool, err error) {
	activating := patch.Status != nil && *patch.Status == StatusActive
	disabling := patch.Status != nil && *patch.Status == StatusDisabled
	if activating {
		done := s.deletions.BeginActivity(userID)
		if done == nil {
			return false, deletionPending()
		}
		defer done()
	}
	if patch.Status != nil && !activating && !disabling {
		return false, fmt.Errorf("identity: invalid status %q", *patch.Status)
	}
	var groupIDs []string
	if patch.GroupIDs != nil {
		seen := make(map[string]struct{}, len(*patch.GroupIDs))
		for _, id := range *patch.GroupIDs {
			if !httpx.IsUUID(id) {
				return false, httpx.ValidationFailed("request body", httpx.Issue{Path: "groupIds", Message: "Expected UUIDs"})
			}
			low := strings.ToLower(id)
			if _, ok := seen[low]; !ok {
				seen[low] = struct{}{}
				groupIDs = append(groupIDs, low)
			}
		}
	}
	if patch.StorageQuotaOverride != nil && !patch.StorageQuotaOverride.Valid() {
		return false, httpx.ValidationFailed("request body", httpx.Issue{Path: "storageQuotaOverride", Message: "Invalid storage quota rule"})
	}
	var quotaSet bool
	var quotaMode string
	var quotaBytes *int64
	if patch.StorageQuotaOverride != nil {
		norm := patch.StorageQuotaOverride.Normalized()
		quotaSet = true
		quotaMode = norm.Mode
		quotaBytes = norm.Bytes
	}
	err = s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		current, err := lockAccountState(ctx, tx, userID)
		if err != nil || current == nil {
			return err
		}
		found = true
		if activating && current.Deleting {
			return deletionPending()
		}
		_, currentPerms, err := s.UserGroups(ctx, tx, userID)
		if err != nil {
			return err
		}
		nextPerms := currentPerms
		if patch.GroupIDs != nil {
			var matched int
			nextPerms, matched, err = permsForGroupIDs(ctx, tx, groupIDs)
			if err != nil {
				return err
			}
			if matched != len(groupIDs) {
				return httpx.ValidationFailed("request body", httpx.Issue{Path: "groupIds", Message: "Contains an unknown permission group"})
			}
		}
		if patch.ActorPerms != 0 {
			if !patch.ActorPerms.Contains(currentPerms) || !patch.ActorPerms.Contains(nextPerms) {
				return httpx.Forbidden()
			}
		}
		demoting := patch.GroupIDs != nil && !nextPerms.IsAdmin()
		if currentPerms.IsAdmin() && current.Status == StatusActive && (demoting || disabling) {
			if err := s.assertCanRemoveAdmin(ctx, tx, userID); err != nil {
				return err
			}
		}

		now := s.now()
		next := current.AccountState
		switch {
		case activating:
			next = activeState()
		case disabling:
			next = current.disabled(DisabledByAdministrator, now)
		}
		_, err = tx.Exec(ctx, `
			update "user" set updated_at = $2,
				status = $3, disabled_at = $4, admin_suspended_at = $5,
				storage_quota_mode = case when $6 then $7 else storage_quota_mode end,
				storage_quota_bytes = case when $6 then $8 else storage_quota_bytes end
			where id = $1`,
			userID, now, next.Status, next.DisabledAt, next.AdminSuspendedAt,
			quotaSet, quotaMode, quotaBytes)
		if err != nil {
			return err
		}
		if patch.GroupIDs != nil {
			if err := replaceUserGroups(ctx, tx, userID, groupIDs); err != nil {
				return err
			}
		}
		if disabling {
			return auth.DeleteAllForUser(ctx, tx, userID)
		}
		return nil
	})
	if err != nil || !found {
		return found, err
	}
	s.InvalidateUserSessions(userID)
	return true, nil
}

func deletionPending() *httpx.Error {
	return httpx.Conflict("Account deletion is in progress.").WithCode("account_deletion_in_progress")
}

// ReactivationResult is the outcome of ReactivateSelf.
type ReactivationResult int

const (
	Reactivated ReactivationResult = iota
	// ReactivationNotFound: the account no longer exists.
	ReactivationNotFound
	// ReactivationSuspended: an administrator suspended the account, and
	// only an administrator can reactivate it.
	ReactivationSuspended
)

// ReactivateSelf sets a self-disabled account back to active. It rewrites
// the row (and bumps updated_at) even for an account that is already active.
func (s *Service) ReactivateSelf(ctx context.Context, userID string) (ReactivationResult, error) {
	done := s.deletions.BeginActivity(userID)
	if done == nil {
		return 0, deletionPending()
	}
	defer done()
	result, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (ReactivationResult, error) {
		row, err := lockAccountState(ctx, tx, userID)
		if err != nil {
			return 0, err
		}
		if row == nil {
			return ReactivationNotFound, nil
		}
		if row.Deleting {
			return 0, deletionPending()
		}
		if row.AdminSuspendedAt != nil {
			return ReactivationSuspended, nil
		}
		return Reactivated, writeAccountState(ctx, tx, userID, activeState(), s.now())
	})
	if err == nil && result == Reactivated {
		s.InvalidateUserSessions(userID)
	}
	return result, err
}

// ReactivateMe is reactivateMe for a session still signed in to a disabled
// account. A suspended account gets AccountBanned.
func (s *Service) ReactivateMe(ctx context.Context, userID string) error {
	result, err := s.ReactivateSelf(ctx, userID)
	if err != nil {
		return err
	}
	if result != Reactivated {
		return AccountBanned()
	}
	return nil
}

// createUser inserts an account with storage_quota_mode = 'inherit' (governed
// by its groups and the instance default) and assigns either the admin group
// (when firstAdmin) or the default group(s). The caller adds its sign-in
// method in the same transaction.
func (s *Service) createUser(ctx context.Context, tx pgx.Tx, id, username string, firstAdmin bool) (*auth.User, error) {
	username, err := NormalizeUsername(username)
	if err != nil {
		return nil, err
	}
	if err := assertUsernameAvailable(ctx, tx, username, ""); err != nil {
		return nil, err
	}
	var user auth.User
	err = tx.QueryRow(ctx,
		`insert into "user" as u (id, username) values ($1, $2)
		 returning `+auth.UserColumns,
		id, username,
	).Scan(auth.UserScanTargets(&user)...)
	if db.IsUniqueViolation(err, "user_username_lower_unique") {
		return nil, UsernameTaken()
	}
	if err != nil {
		return nil, err
	}
	if firstAdmin {
		if err := assignGroupBySlug(ctx, tx, user.ID, GroupAdminSlug); err != nil {
			return nil, err
		}
		user.Perms = auth.PermAll
	} else {
		if err := assignDefaultGroups(ctx, tx, user.ID); err != nil {
			return nil, err
		}
		_, perms, err := s.UserGroups(ctx, tx, user.ID)
		if err != nil {
			return nil, err
		}
		user.Perms = perms
	}
	return &user, nil
}

func assertUsernameAvailable(ctx context.Context, q db.Querier, username, excludeUserID string) error {
	var taken bool
	err := q.QueryRow(ctx,
		`select exists (select 1 from "user" where lower(username) = $1 and ($2::uuid is null or id <> $2::uuid))`,
		strings.ToLower(username), db.NullIfEmpty(excludeUserID),
	).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return UsernameTaken()
	}
	return nil
}

// ProfilePatch is the updateMe body. Nil fields are left alone.
type ProfilePatch struct {
	Username                 *string
	DisplayName              *string
	ClipAnnouncementsEnabled *bool
}

// UpdateProfile applies updateMe. The username is normalized, must be
// editable (not managed by the OIDC provider, unless it is resent
// unchanged) and free; the display name is normalized, "" clearing it.
// Every call bumps updated_at.
func (s *Service) UpdateProfile(ctx context.Context, userID string, patch ProfilePatch) (*auth.User, error) {
	now := s.now()
	var displayName *string
	if patch.Username != nil {
		username, err := NormalizeUsername(*patch.Username)
		if err != nil {
			return nil, err
		}
		if err := s.assertUsernameEditable(ctx, userID, username); err != nil {
			return nil, err
		}
		if err := assertUsernameAvailable(ctx, s.pool, username, userID); err != nil {
			return nil, err
		}
		patch.Username = &username
	}
	if patch.DisplayName != nil {
		var err error
		displayName, err = NormalizeDisplayName(*patch.DisplayName)
		if err != nil {
			return nil, err
		}
	}
	var user auth.User
	err := s.pool.QueryRow(ctx, `
		update "user" as u set updated_at = $2, username = coalesce($3, username),
			display_name = case when $4 then $5 else display_name end,
			clip_announcements_enabled = coalesce($6, clip_announcements_enabled)
		where u.id = $1 returning `+auth.UserColumns,
		userID, now, patch.Username, patch.DisplayName != nil, displayName, patch.ClipAnnouncementsEnabled,
	).Scan(auth.UserScanTargets(&user)...)
	if db.IsUniqueViolation(err, "user_username_lower_unique") {
		return nil, UsernameTaken()
	}
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("User not found.")
	}
	if err != nil {
		return nil, err
	}
	s.InvalidateUserSessions(userID)
	return &user, nil
}

func (s *Service) assertUsernameEditable(ctx context.Context, userID, username string) error {
	managed, err := s.OIDCManaged(ctx, userID)
	if err != nil || !managed[userID].Username {
		return err
	}
	var current string
	err = s.pool.QueryRow(ctx, `select username from "user" where id = $1`, userID).Scan(&current)
	if err != nil && !db.IsNoRows(err) {
		return err
	}
	// Resending the current name is not a change, so a form that always
	// sends every field keeps working.
	if current == username {
		return nil
	}
	return usernameManaged()
}

// UpdateThemePreferences saves the theme shared by the user's devices
// (updateMyThemePreferences); prefs is the validated ThemePreferences JSON.
// It leaves updated_at alone: that is the revision avatar and banner
// uploads compare, and theme edits arrive often enough (clicking through
// themes) to make those uploads fail as stale.
func (s *Service) UpdateThemePreferences(ctx context.Context, userID string, prefs json.RawMessage) (*auth.User, error) {
	var user auth.User
	err := s.pool.QueryRow(ctx,
		`update "user" as u set theme_preferences = $2::jsonb where u.id = $1 returning `+auth.UserColumns,
		userID, string(prefs),
	).Scan(auth.UserScanTargets(&user)...)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("User not found.")
	}
	if err != nil {
		return nil, err
	}
	s.InvalidateUserSessions(userID)
	return &user, nil
}
