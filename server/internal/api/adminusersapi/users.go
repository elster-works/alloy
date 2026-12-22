package adminusersapi

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/cursor"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// AdminUser is the AdminUser schema: a user as the admin user list shows
// it.
type AdminUser struct {
	ID                   string                            `json:"id"`
	Username             string                            `json:"username"`
	DisplayName          *string                           `json:"displayName"`
	Image                *string                           `json:"image"`
	Groups               []identity.PermissionGroupSummary `json:"groups"`
	Permissions          []string                          `json:"permissions"`
	Status               string                            `json:"status"`
	DisabledAt           *httpx.Time                       `json:"disabledAt"`
	AdminSuspendedAt     *httpx.Time                       `json:"adminSuspendedAt"`
	CreatedAt            httpx.Time                        `json:"createdAt"`
	StorageQuotaBytes    *int64                            `json:"storageQuotaBytes"`
	StorageQuotaOverride storage.QuotaRule                 `json:"storageQuotaOverride"`
	StorageUsedBytes     int64                             `json:"storageUsedBytes"`
	ClipCount            int64                             `json:"clipCount"`
	// GroupsManaged is true while the OIDC provider sets this user's groups
	// on every sign-in, so a change made here lasts only until the next one.
	GroupsManaged bool `json:"groupsManaged"`
	// QuotaManaged is true while the OIDC provider syncs this user's per-user
	// storage quota override on every sign-in.
	QuotaManaged bool `json:"quotaManaged"`
	oidcLinked   bool
}

type userViewOptions struct {
	oidcManagesGroups bool
	oidcManagesQuotas bool
	defaultQuota      *int64
}

// adminUserColumns are the "user" columns of an AdminUser plus its clip
// count, in the order scanTargets reads them. The count is a correlated
// subquery on clip_author_listed_at_idx, so a page is one statement. Failed
// clips are not counted.
const adminUserColumns = `u.id, u.username, u.display_name, u.image, u.status, u.disabled_at,
	u.admin_suspended_at, u.created_at, u.storage_quota_mode, u.storage_quota_bytes,
	(select count(*) from clip c where c.author_id = u.id and c.status <> 'failed'),
	exists (select 1 from auth_account a where a.user_id = u.id and a.provider_id = 'oidc')`

func (u *AdminUser) scanTargets() []any {
	return []any{&u.ID, &u.Username, &u.DisplayName, &u.Image, &u.Status, &u.DisabledAt,
		&u.AdminSuspendedAt, &u.CreatedAt, &u.StorageQuotaOverride.Mode, &u.StorageQuotaOverride.Bytes, &u.ClipCount, &u.oidcLinked}
}

// userListQuery is a validated listAdminUsers request.
type userListQuery struct {
	limit int
	// search is the trimmed username filter, "" for none.
	search string
	// after is where the previous page ended; nil for the first page.
	after *position
}

type position struct {
	createdAt time.Time
	id        string
}

// userCursor is the cursor payload, the last row of a page: the list is
// ordered by created_at desc, id desc, and the unique id breaks ties.
type userCursor struct {
	CreatedAt string `json:"createdAt"`
	ID        string `json:"id"`
}

func encodeUserCursor(u *AdminUser) string {
	return cursor.Encode(userCursor{CreatedAt: time.Time(u.CreatedAt).UTC().Format(time.RFC3339Nano), ID: u.ID})
}

// decodeUserCursor reads a cursor from encodeUserCursor. The id is compared
// as a uuid in SQL, so a crafted cursor with another shape is refused here
// rather than becoming a database error.
func decodeUserCursor(raw string) (*position, error) {
	fields, err := cursor.Decode(raw)
	if err != nil {
		return nil, err
	}
	createdAt, err := fields.Time("createdAt")
	if err != nil {
		return nil, err
	}
	id, err := fields.String("id")
	if err != nil || !httpx.IsUUID(id) {
		return nil, httpx.InvalidCursor()
	}
	return &position{createdAt: createdAt, id: strings.ToLower(id)}, nil
}

// userPage is the AdminUserPage schema.
type userPage struct {
	httpx.Page[AdminUser]
	Total int64 `json:"total"`
}

// listUsers reads one page of the admin user list. The total and the page
// go to Postgres in one batch (two statements, one round trip); storage
// usage for the page is one more query.
//
// search is an ILIKE substring match whose % and _ are not escaped, as the
// spec states. The user table has no trigram index, so a search scans it;
// so does the unfiltered list, which sorts every row (no index on
// created_at). Both are fine at the size of a self-hosted instance's user
// table.
func listUsers(ctx context.Context, pool *pgxpool.Pool, q userListQuery, opts userViewOptions) (userPage, error) {
	var (
		filters []string
		args    []any
	)
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if q.search != "" {
		filters = append(filters, "u.username ilike "+arg("%"+q.search+"%"))
	}
	searchWhere := ""
	if len(filters) > 0 {
		searchWhere = " where " + strings.Join(filters, " and ")
	}
	countArgs := append([]any(nil), args...)
	if q.after != nil {
		createdAt, id := arg(q.after.createdAt), arg(q.after.id)
		filters = append(filters,
			fmt.Sprintf("(u.created_at, u.id) < (%s::timestamptz, %s::uuid)", createdAt, id))
	}
	pageWhere := ""
	if len(filters) > 0 {
		pageWhere = " where " + strings.Join(filters, " and ")
	}
	limit := arg(q.limit + 1)

	batch := &pgx.Batch{}
	batch.Queue(`select count(*) from "user" u`+searchWhere, countArgs...)
	batch.Queue(`select `+adminUserColumns+` from "user" u`+pageWhere+
		` order by u.created_at desc, u.id desc limit `+limit, args...)
	results := pool.SendBatch(ctx, batch)
	defer results.Close()

	var page userPage
	if err := results.QueryRow().Scan(&page.Total); err != nil {
		return userPage{}, fmt.Errorf("count admin users: %w", err)
	}
	rows, err := results.Query()
	if err != nil {
		return userPage{}, fmt.Errorf("list admin users: %w", err)
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AdminUser, error) {
		var u AdminUser
		return u, row.Scan(u.scanTargets()...)
	})
	if err != nil {
		return userPage{}, fmt.Errorf("list admin users: %w", err)
	}
	if err := results.Close(); err != nil {
		return userPage{}, fmt.Errorf("list admin users: %w", err)
	}

	next := ""
	if len(users) > q.limit {
		users = users[:q.limit]
		next = encodeUserCursor(&users[len(users)-1])
	}
	if err := addUserDetails(ctx, pool, users, opts); err != nil {
		return userPage{}, err
	}
	page.Page = httpx.NewPage(users, next)
	return page, nil
}

// getUser reads one AdminUser, or nil when the account does not exist.
func getUser(ctx context.Context, pool *pgxpool.Pool, id string, opts userViewOptions) (*AdminUser, error) {
	var u AdminUser
	err := pool.QueryRow(ctx, `select `+adminUserColumns+` from "user" u where u.id = $1`, id).
		Scan(u.scanTargets()...)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("select admin user: %w", err)
	}
	users := []AdminUser{u}
	if err := addUserDetails(ctx, pool, users, opts); err != nil {
		return nil, err
	}
	return &users[0], nil
}

// addUserDetails fills StorageUsedBytes, effective StorageQuotaBytes, Groups,
// Permissions, GroupsManaged and QuotaManaged for every user in batch queries.
func addUserDetails(ctx context.Context, pool *pgxpool.Pool, users []AdminUser, opts userViewOptions) error {
	if len(users) == 0 {
		return nil
	}
	ids := make([]string, len(users))
	for i := range users {
		ids[i] = users[i].ID
	}
	usage, err := storage.SourceStorageUsedBytesByUserIDs(ctx, pool, ids)
	if err != nil {
		return err
	}
	groupsByUser, permsByUser, groupQuotasByUser, err := identity.LoadUserGroupsBatch(ctx, pool, ids)
	if err != nil {
		return err
	}
	for i := range users {
		uid := users[i].ID
		users[i].StorageUsedBytes = usage[uid]
		if g := groupsByUser[uid]; g != nil {
			users[i].Groups = g
		} else {
			users[i].Groups = []identity.PermissionGroupSummary{}
		}
		users[i].Permissions = permsByUser[uid].Names()
		users[i].StorageQuotaOverride = users[i].StorageQuotaOverride.Normalized()
		users[i].StorageQuotaBytes = storage.ResolveQuota(
			users[i].StorageQuotaOverride,
			groupQuotasByUser[uid],
			opts.defaultQuota,
		)
		users[i].GroupsManaged = opts.oidcManagesGroups && users[i].oidcLinked
		users[i].QuotaManaged = opts.oidcManagesQuotas && users[i].oidcLinked
	}
	return nil
}
