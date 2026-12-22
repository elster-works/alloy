package identity

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

const (
	// GroupAdminSlug is the built-in system administrator group slug.
	GroupAdminSlug = "admin"
	// GroupMemberSlug is the built-in default member group slug.
	GroupMemberSlug = "member"
)

// GroupSlugPattern matches valid permission group slugs.
var GroupSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// PermissionGroupSummary is the PermissionGroupSummary schema.
type PermissionGroupSummary struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// PermissionGroup is the AdminPermissionGroup schema.
type PermissionGroup struct {
	ID             string            `json:"id"`
	Slug           string            `json:"slug"`
	Name           string            `json:"name"`
	Permissions    []string          `json:"permissions"`
	IsSystem       bool              `json:"isSystem"`
	IsDefault      bool              `json:"isDefault"`
	OIDCClaimValue *string           `json:"oidcClaimValue"`
	StorageQuota   storage.QuotaRule `json:"storageQuota"`
	MemberCount    int               `json:"memberCount"`
	CreatedAt      httpx.Time        `json:"createdAt"`
	UpdatedAt      httpx.Time        `json:"updatedAt"`
}

// CreateGroupInput is a validated createAdminGroup body.
type CreateGroupInput struct {
	// ActorPerms is the caller's effective permissions: a group may only
	// grant what its creator holds.
	ActorPerms     auth.PermSet
	Slug           string
	Name           string
	Permissions    []string
	IsDefault      bool
	OIDCClaimValue *string
	StorageQuota   storage.QuotaRule
}

// UpdateGroupPatch is a validated updateAdminGroup body.
type UpdateGroupPatch struct {
	// ActorPerms is the caller's effective permissions, which must cover the
	// group's permissions before and after the change.
	ActorPerms     auth.PermSet
	Name           *string
	Permissions    *[]string
	IsDefault      *bool
	OIDCClaimValue httpx.Optional[string]
	StorageQuota   *storage.QuotaRule
}

const permissionGroupSelect = `
	select g.id, g.slug, g.name, g.permissions, g.is_system, g.is_default,
	       g.oidc_claim_value, g.storage_quota_mode, g.storage_quota_bytes,
	       (select count(*)::int from user_group ug where ug.group_id = g.id),
	       g.created_at, g.updated_at
	from permission_group g`

func scanPermissionGroup(g *PermissionGroup) []any {
	return []any{
		&g.ID, &g.Slug, &g.Name, &g.Permissions, &g.IsSystem, &g.IsDefault,
		&g.OIDCClaimValue, &g.StorageQuota.Mode, &g.StorageQuota.Bytes, &g.MemberCount, &g.CreatedAt, &g.UpdatedAt,
	}
}

func normalizeGroupRow(g *PermissionGroup) {
	set, _ := auth.ParsePermSet(g.Permissions)
	g.Permissions = set.Names()
}

// groupAboveActor is the 403 for creating, changing or deleting a group that
// grants a permission the caller does not hold. Without it, instance:manage
// alone could hand out every other permission.
func groupAboveActor() *httpx.Error {
	return httpx.NewError(http.StatusForbidden, "forbidden",
		"You cannot manage a permission group that grants permissions you do not hold.")
}

// checkDefaultGroup refuses a default group that would make every new account
// a user or instance manager.
func checkDefaultGroup(isDefault bool, perms auth.PermSet) error {
	if isDefault && perms.HasAny(auth.PermUsersManage, auth.PermInstanceManage) {
		return httpx.ValidationFailed("request body", httpx.Issue{
			Path:    "isDefault",
			Message: "A default group cannot grant users:manage or instance:manage",
		})
	}
	return nil
}

// ListGroups returns every permission group, system groups first then by name.
func (s *Service) ListGroups(ctx context.Context) ([]PermissionGroup, error) {
	items, err := db.Collect(ctx, s.pool, db.Scan(scanPermissionGroup),
		permissionGroupSelect+` order by g.is_system desc, lower(g.name) asc, g.id asc`)
	if err != nil {
		return nil, err
	}
	for i := range items {
		normalizeGroupRow(&items[i])
	}
	return items, nil
}

// CreateGroup inserts a new custom permission group.
func (s *Service) CreateGroup(ctx context.Context, in CreateGroupInput) (PermissionGroup, error) {
	set, ok := auth.ParsePermSet(in.Permissions)
	if !ok {
		return PermissionGroup{}, httpx.ValidationFailed("request body", httpx.Issue{Path: "permissions", Message: "Contains an unknown permission"})
	}
	if !in.ActorPerms.Contains(set) {
		return PermissionGroup{}, groupAboveActor()
	}
	if err := checkDefaultGroup(in.IsDefault, set); err != nil {
		return PermissionGroup{}, err
	}
	quota := in.StorageQuota
	if quota.Mode == "" {
		quota = storage.InheritQuotaRule()
	}
	if !quota.Valid() {
		return PermissionGroup{}, httpx.ValidationFailed("request body", httpx.Issue{Path: "storageQuota", Message: "Invalid storage quota rule"})
	}
	now := s.now()
	var created PermissionGroup
	err := s.pool.QueryRow(ctx,
		`insert into permission_group (slug, name, permissions, is_system, is_default, oidc_claim_value, storage_quota_mode, storage_quota_bytes, created_at, updated_at)
		 values ($1, $2, $3, false, $4, $5, $6, $7, $8, $8)
		 returning id, slug, name, permissions, is_system, is_default, oidc_claim_value, storage_quota_mode, storage_quota_bytes, 0, created_at, updated_at`,
		in.Slug, in.Name, set.Names(), in.IsDefault, in.OIDCClaimValue, quota.Mode, quota.Bytes, now,
	).Scan(scanPermissionGroup(&created)...)
	if db.IsUniqueViolation(err) {
		return PermissionGroup{}, httpx.NewError(http.StatusConflict, "group_slug_taken", "A permission group with that slug already exists.")
	}
	if err != nil {
		return PermissionGroup{}, err
	}
	normalizeGroupRow(&created)
	return created, nil
}

// UpdateGroup updates a permission group and invalidates cached sessions.
// Returns nil when the group does not exist.
func (s *Service) UpdateGroup(ctx context.Context, groupID string, patch UpdateGroupPatch) (*PermissionGroup, error) {
	if !httpx.IsUUID(groupID) {
		return nil, nil
	}
	var nextPerms []string
	var nextPermSet auth.PermSet
	if patch.Permissions != nil {
		set, ok := auth.ParsePermSet(*patch.Permissions)
		if !ok {
			return nil, httpx.ValidationFailed("request body", httpx.Issue{Path: "permissions", Message: "Contains an unknown permission"})
		}
		nextPerms = set.Names()
		nextPermSet = set
	}
	if patch.StorageQuota != nil && !patch.StorageQuota.Valid() {
		return nil, httpx.ValidationFailed("request body", httpx.Issue{Path: "storageQuota", Message: "Invalid storage quota rule"})
	}
	var updated *PermissionGroup
	err := s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		var cur PermissionGroup
		err := tx.QueryRow(ctx,
			`select id, slug, name, permissions, is_system, is_default, oidc_claim_value, storage_quota_mode, storage_quota_bytes, 0, created_at, updated_at
			 from permission_group where id = $1 for update`,
			groupID,
		).Scan(scanPermissionGroup(&cur)...)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		curPermSet, _ := auth.ParsePermSet(cur.Permissions)
		if patch.Permissions == nil {
			nextPermSet = curPermSet
		}
		if !patch.ActorPerms.Contains(curPermSet) || !patch.ActorPerms.Contains(nextPermSet) {
			return groupAboveActor()
		}
		if cur.IsSystem && !nextPermSet.IsAdmin() {
			return httpx.ValidationFailed("request body", httpx.Issue{
				Path:    "permissions",
				Message: "The system admin group must keep instance:manage and users:manage",
			})
		}
		name := cur.Name
		if patch.Name != nil {
			name = *patch.Name
		}
		perms := cur.Permissions
		if patch.Permissions != nil {
			perms = nextPerms
		}
		isDefault := cur.IsDefault
		if patch.IsDefault != nil {
			isDefault = *patch.IsDefault
		}
		if err := checkDefaultGroup(isDefault, nextPermSet); err != nil {
			return err
		}
		claimVal := cur.OIDCClaimValue
		if patch.OIDCClaimValue.Set {
			claimVal = patch.OIDCClaimValue.Ptr()
		}
		quota := cur.StorageQuota
		if patch.StorageQuota != nil {
			quota = patch.StorageQuota.Normalized()
		}
		var before signInWays
		if patch.Permissions != nil {
			var err error
			before, err = adminSignInWays(ctx, tx, s.currentSignInMethods(), "")
			if err != nil {
				return err
			}
		}
		now := s.now()
		if _, err := tx.Exec(ctx,
			`update permission_group
			 set name = $2, permissions = $3, is_default = $4, oidc_claim_value = $5,
			     storage_quota_mode = $6, storage_quota_bytes = $7, updated_at = $8
			 where id = $1`,
			groupID, name, perms, isDefault, claimVal, quota.Mode, quota.Bytes, now,
		); err != nil {
			return err
		}
		if patch.Permissions != nil {
			if err := s.assertAdminSignInKept(ctx, tx, before, ""); err != nil {
				return err
			}
		}
		var out PermissionGroup
		if err := tx.QueryRow(ctx, permissionGroupSelect+` where g.id = $1`, groupID).
			Scan(scanPermissionGroup(&out)...); err != nil {
			return err
		}
		normalizeGroupRow(&out)
		updated = &out
		return nil
	})
	if (updated != nil || err != nil) && s.sessions != nil {
		s.sessions.InvalidateAll()
	}
	return updated, err
}

// DeleteGroup deletes a custom permission group and invalidates cached
// sessions. actorPerms is the caller's effective permissions, which must
// cover the group's.
func (s *Service) DeleteGroup(ctx context.Context, actorPerms auth.PermSet, groupID string) (bool, error) {
	if !httpx.IsUUID(groupID) {
		return false, nil
	}
	var deleted bool
	err := s.adminAccessTx(ctx, func(tx pgx.Tx) error {
		var isSystem bool
		var rawPerms []string
		err := tx.QueryRow(ctx, `select is_system, permissions from permission_group where id = $1 for update`, groupID).
			Scan(&isSystem, &rawPerms)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if perms, _ := auth.ParsePermSet(rawPerms); !actorPerms.Contains(perms) {
			return groupAboveActor()
		}
		if isSystem {
			return httpx.BadRequest("System permission groups cannot be deleted.")
		}
		before, err := adminSignInWays(ctx, tx, s.currentSignInMethods(), "")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from permission_group where id = $1`, groupID); err != nil {
			return err
		}
		if err := s.assertAdminSignInKept(ctx, tx, before, ""); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	if (deleted || err != nil) && s.sessions != nil {
		s.sessions.InvalidateAll()
	}
	return deleted, err
}

// UserGroups returns the groups a user belongs to and their combined PermSet.
func (s *Service) UserGroups(ctx context.Context, q db.Querier, userID string) ([]PermissionGroupSummary, auth.PermSet, error) {
	rows, err := q.Query(ctx,
		`select g.id, g.slug, g.name, g.permissions
		 from user_group ug
		 join permission_group g on g.id = ug.group_id
		 where ug.user_id = $1
		 order by g.is_system desc, lower(g.name) asc, g.id asc`,
		userID,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	groups := make([]PermissionGroupSummary, 0)
	var perms auth.PermSet
	for rows.Next() {
		var g PermissionGroupSummary
		var raw []string
		if err := rows.Scan(&g.ID, &g.Slug, &g.Name, &raw); err != nil {
			return nil, 0, err
		}
		p, _ := auth.ParsePermSet(raw)
		perms |= p
		groups = append(groups, g)
	}
	return groups, perms, rows.Err()
}

// LoadUserGroupsBatch returns group summaries, combined PermSets, and combined
// group QuotaRules for a slice of user IDs in one query.
func LoadUserGroupsBatch(ctx context.Context, q db.Querier, userIDs []string) (map[string][]PermissionGroupSummary, map[string]auth.PermSet, map[string]storage.QuotaRule, error) {
	groups := make(map[string][]PermissionGroupSummary, len(userIDs))
	perms := make(map[string]auth.PermSet, len(userIDs))
	quotaLists := make(map[string][]storage.QuotaRule, len(userIDs))
	quotas := make(map[string]storage.QuotaRule, len(userIDs))
	if len(userIDs) == 0 {
		return groups, perms, quotas, nil
	}
	rows, err := q.Query(ctx,
		`select ug.user_id, g.id, g.slug, g.name, g.permissions, g.storage_quota_mode, g.storage_quota_bytes
		 from user_group ug
		 join permission_group g on g.id = ug.group_id
		 where ug.user_id = any($1::uuid[])
		 order by g.is_system desc, lower(g.name) asc, g.id asc`,
		userIDs,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		var g PermissionGroupSummary
		var raw []string
		var rule storage.QuotaRule
		if err := rows.Scan(&userID, &g.ID, &g.Slug, &g.Name, &raw, &rule.Mode, &rule.Bytes); err != nil {
			return nil, nil, nil, err
		}
		p, _ := auth.ParsePermSet(raw)
		perms[userID] |= p
		groups[userID] = append(groups[userID], g)
		quotaLists[userID] = append(quotaLists[userID], rule)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	for userID, rules := range quotaLists {
		quotas[userID] = storage.CombineGroupQuotaRules(rules)
	}
	return groups, perms, quotas, nil
}

func assignDefaultGroups(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx,
		`insert into user_group (user_id, group_id)
		 select $1, id from permission_group where is_default = true
		 on conflict do nothing`,
		userID,
	)
	return err
}

// oidcGroupsOrDefault resolves a groups claim to group ids, sorted. A claim
// that matches no group resolves to the default groups, so an identity the
// provider gives no Funkbild group is a regular new account, never one without
// any permission.
func oidcGroupsOrDefault(ctx context.Context, q db.Querier, claimValues []string) (groupIDs []string, isAdmin bool, err error) {
	groupIDs, isAdmin, err = matchOIDCGroups(ctx, q, claimValues)
	if err != nil || len(groupIDs) > 0 {
		return groupIDs, isAdmin, err
	}
	// Default groups never hold the admin permissions.
	groupIDs, err = db.Collect(ctx, q, pgx.RowTo[string],
		`select id from permission_group where is_default = true order by id`)
	return groupIDs, false, err
}

func assignGroupBySlug(ctx context.Context, tx pgx.Tx, userID, slug string) error {
	_, err := tx.Exec(ctx,
		`insert into user_group (user_id, group_id)
		 select $1, id from permission_group where slug = $2
		 on conflict do nothing`,
		userID, slug,
	)
	return err
}

func replaceUserGroups(ctx context.Context, tx pgx.Tx, userID string, groupIDs []string) error {
	if _, err := tx.Exec(ctx, `delete from user_group where user_id = $1`, userID); err != nil {
		return err
	}
	if len(groupIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx,
		`insert into user_group (user_id, group_id)
		 select $1, id from permission_group where id = any($2::uuid[])
		 on conflict do nothing`,
		userID, groupIDs,
	)
	return err
}

func userGroupIDs(ctx context.Context, q db.Querier, userID string) ([]string, error) {
	rows, err := q.Query(ctx, `select group_id from user_group where user_id = $1 order by group_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func permsForGroupIDs(ctx context.Context, q db.Querier, groupIDs []string) (auth.PermSet, int, error) {
	if len(groupIDs) == 0 {
		return 0, 0, nil
	}
	rows, err := q.Query(ctx, `select permissions from permission_group where id = any($1::uuid[])`, groupIDs)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var set auth.PermSet
	var count int
	for rows.Next() {
		var raw []string
		if err := rows.Scan(&raw); err != nil {
			return 0, 0, err
		}
		p, _ := auth.ParsePermSet(raw)
		set |= p
		count++
	}
	return set, count, rows.Err()
}

// matchOIDCGroups resolves raw OIDC group claim strings against the instance's
// permission groups. Each group matches its oidc_claim_value when set, or its
// slug (case-insensitively; the built-in member group also matches "user" when
// no group explicitly claims "user").
func matchOIDCGroups(ctx context.Context, q db.Querier, claimValues []string) (groupIDs []string, isAdmin bool, err error) {
	if len(claimValues) == 0 {
		return nil, false, nil
	}
	claims := make(map[string]struct{}, len(claimValues))
	for _, v := range claimValues {
		if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
			claims[s] = struct{}{}
		}
	}
	if len(claims) == 0 {
		return nil, false, nil
	}
	rows, err := q.Query(ctx, `select id, slug, oidc_claim_value, permissions from permission_group order by id`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	type groupRow struct {
		id, slug string
		claim    *string
		perms    auth.PermSet
	}
	var all []groupRow
	hasExplicitUser := false
	for rows.Next() {
		var r groupRow
		var raw []string
		if err := rows.Scan(&r.id, &r.slug, &r.claim, &raw); err != nil {
			return nil, false, err
		}
		r.perms, _ = auth.ParsePermSet(raw)
		if r.slug == "user" || (r.claim != nil && strings.EqualFold(strings.TrimSpace(*r.claim), "user")) {
			hasExplicitUser = true
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	var combined auth.PermSet
	for _, g := range all {
		target := g.slug
		if g.claim != nil && strings.TrimSpace(*g.claim) != "" {
			target = strings.ToLower(strings.TrimSpace(*g.claim))
		}
		_, matched := claims[target]
		if !matched && !hasExplicitUser && g.slug == GroupMemberSlug && g.claim == nil {
			_, matched = claims["user"]
		}
		if matched {
			groupIDs = append(groupIDs, g.id)
			combined |= g.perms
		}
	}
	slices.Sort(groupIDs)
	return groupIDs, combined.IsAdmin(), nil
}
