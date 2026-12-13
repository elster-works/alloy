package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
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
	Role     string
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
		`select role, status, disabled_at, admin_suspended_at, deletion_requested_at is not null from "user" where id = $1 for update`, userID,
	).Scan(&row.Role, &row.Status, &row.DisabledAt, &row.AdminSuspendedAt, &row.Deleting)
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
// other active admin keeps a usable sign-in method. found is false when the
// account does not exist. Sessions are left alone. DisableSelf ends them.
func (s *Service) DisableUser(ctx context.Context, userID string, source DisableSource) (disabledAt time.Time, found bool, err error) {
	return s.disable(ctx, userID, source, false)
}

// BeginDeletion disables the account, records the irreversible deletion
// request and revokes every session under the same user row lock as sign-in.
func (s *Service) BeginDeletion(ctx context.Context, userID string, source DisableSource) (bool, error) {
	_, found, err := s.disable(ctx, userID, source, true)
	return found, err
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
		if !deleting {
			return nil
		}
		if !row.Deleting {
			if _, err := tx.Exec(ctx, `update "user" set deletion_requested_at = $2 where id = $1`, userID, now); err != nil {
				return err
			}
		}
		return auth.DeleteAllForUser(ctx, tx, userID)
	})
	return disabledAt, found, err
}

// DisableSelf is disableMe: the owner disables their account, then every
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
	if err := auth.DeleteAllForUser(ctx, s.pool, userID); err != nil {
		return time.Time{}, err
	}
	return disabledAt, nil
}

// AdminUserPatch is the updateAdminUser body after validation. Nil fields
// are left alone.
type AdminUserPatch struct {
	Role   *string
	Status *string
	// StorageQuotaBytes: Set with Null means unlimited.
	StorageQuotaBytes httpx.Optional[int64]
}

// UpdateUserAsAdmin applies an administrator's role, status and quota
// changes in one transaction with the account row locked, under the
// admin-access lock. Demoting or disabling an active admin is refused with
// LastAdminSignIn unless another active admin keeps a usable sign-in
// method. Disabling is a suspension, and every session of the user ends
// after the commit. found is false when the account does not exist.
//
// The handler guards a status: active change against a running account
// deletion (account_deletion_in_progress), then reads the AdminUser row.
func (s *Service) UpdateUserAsAdmin(ctx context.Context, userID string, patch AdminUserPatch) (found bool, err error) {
	if patch.Role != nil && !validRole(*patch.Role) {
		return false, fmt.Errorf("identity: invalid role %q", *patch.Role)
	}
	if patch.Status != nil && *patch.Status != StatusActive && *patch.Status != StatusDisabled {
		return false, fmt.Errorf("identity: invalid status %q", *patch.Status)
	}
	err = s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		current, err := lockAccountState(ctx, tx, userID)
		if err != nil || current == nil {
			return err
		}
		found = true
		nextRole, nextStatus := current.Role, current.Status
		if patch.Role != nil {
			nextRole = *patch.Role
		}
		if patch.Status != nil {
			nextStatus = *patch.Status
			if nextStatus == StatusActive && current.Deleting {
				return deletionPending()
			}
		}
		losesAdminAccess := current.Role == RoleAdmin && current.Status == StatusActive &&
			(nextRole != RoleAdmin || nextStatus != StatusActive)
		if losesAdminAccess {
			if err := s.assertCanRemoveAdmin(ctx, tx, userID); err != nil {
				return err
			}
		}

		now := s.now()
		sets := []string{"updated_at = $2"}
		args := []any{userID, now}
		add := func(column string, value any) {
			args = append(args, value)
			sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
		}
		if patch.Role != nil {
			add("role", *patch.Role)
		}
		if patch.Status != nil {
			next := activeState()
			if *patch.Status == StatusDisabled {
				next = current.disabled(DisabledByAdministrator, now)
			}
			add("status", next.Status)
			add("disabled_at", next.DisabledAt)
			add("admin_suspended_at", next.AdminSuspendedAt)
		}
		if patch.StorageQuotaBytes.Set {
			add("storage_quota_bytes", patch.StorageQuotaBytes.Ptr())
		}
		_, err = tx.Exec(ctx, `update "user" set `+strings.Join(sets, ", ")+` where id = $1`, args...)
		return err
	})
	if err != nil || !found {
		return found, err
	}
	// A disabled account must not keep live sessions.
	if patch.Status != nil && *patch.Status == StatusDisabled {
		if err := auth.DeleteAllForUser(ctx, s.pool, userID); err != nil {
			return true, err
		}
	}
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
//
// Callers guard it against a running account deletion: reactivateMe
// answers account_deletion_in_progress, reactivateAccount too.
func (s *Service) ReactivateSelf(ctx context.Context, userID string) (ReactivationResult, error) {
	return db.TxValue(ctx, s.pool, func(tx pgx.Tx) (ReactivationResult, error) {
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
}

// ReactivateMe is reactivateMe for a session still signed in to a disabled
// account. A suspended account gets AccountBanned. The caller holds the
// account-deletion guard around it.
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

// createUser inserts an account with the instance's default storage quota.
// The caller adds its sign-in method in the same transaction.
func (s *Service) createUser(ctx context.Context, tx pgx.Tx, username, role string) (*auth.User, error) {
	username, err := NormalizeUsername(username)
	if err != nil {
		return nil, err
	}
	if err := assertUsernameAvailable(ctx, tx, username, ""); err != nil {
		return nil, err
	}
	var user auth.User
	err = tx.QueryRow(ctx,
		`insert into "user" as u (username, role, storage_quota_bytes) values ($1, $2, $3)
		 returning `+auth.UserColumns,
		username, role, s.settings.Limits().DefaultStorageQuotaBytes,
	).Scan(auth.UserScanTargets(&user)...)
	if db.IsUniqueViolation(err, "user_username_lower_unique") {
		return nil, UsernameTaken()
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func assertUsernameAvailable(ctx context.Context, q db.Querier, username, excludeUserID string) error {
	var taken bool
	err := q.QueryRow(ctx,
		`select exists (select 1 from "user" where lower(username) = $1 and ($2::uuid is null or id <> $2::uuid))`,
		strings.ToLower(username), nullableID(excludeUserID),
	).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return UsernameTaken()
	}
	return nil
}

func nullableID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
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
	sets := []string{"updated_at = $2"}
	args := []any{userID, s.now()}
	add := func(column string, value any) {
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
	}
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
		add("username", username)
	}
	if patch.DisplayName != nil {
		name, err := NormalizeDisplayName(*patch.DisplayName)
		if err != nil {
			return nil, err
		}
		add("display_name", name)
	}
	if patch.ClipAnnouncementsEnabled != nil {
		add("clip_announcements_enabled", *patch.ClipAnnouncementsEnabled)
	}
	var user auth.User
	err := s.pool.QueryRow(ctx,
		`update "user" as u set `+strings.Join(sets, ", ")+` where u.id = $1 returning `+auth.UserColumns,
		args...,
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
	return &user, nil
}

func (s *Service) assertUsernameEditable(ctx context.Context, userID, username string) error {
	managed, err := s.oidcManagesUsername(ctx, userID)
	if err != nil || !managed {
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
	return &user, nil
}
