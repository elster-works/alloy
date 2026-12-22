// Package adminusersapi is the user administration part of the admin tag:
// listing accounts with their storage use, changing role, status and quota,
// deleting accounts, and making passkey invites and recovery links.
package adminusersapi

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/accounts"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// API serves the admin user operations.
type API struct {
	Pool     *pgxpool.Pool
	Sessions *auth.Sessions
	Identity *identity.Service
	Accounts *accounts.Service
}

// Register adds the routes. Every one needs an active session with the
// required permission, checked before any parameter is read.
func (a API) Register(r *httpx.Router) {
	usersManage := httpx.Use(a.Sessions.RequirePerm(auth.PermUsersManage))
	groupsRead := httpx.Use(a.Sessions.RequireAnyPerm(auth.PermInstanceManage, auth.PermUsersManage))
	groupsManage := httpx.Use(a.Sessions.RequirePerm(auth.PermInstanceManage))

	r.Handle("listAdminGroups", http.MethodGet, "/admin/groups", a.listGroups, groupsRead)
	r.Handle("createAdminGroup", http.MethodPost, "/admin/groups", a.createGroup, groupsManage)
	r.Handle("updateAdminGroup", http.MethodPatch, "/admin/groups/{groupId}", httpx.WithUUID("groupId", a.updateGroup), groupsManage)
	r.Handle("deleteAdminGroup", http.MethodDelete, "/admin/groups/{groupId}", httpx.WithUUID("groupId", a.deleteGroup), groupsManage)

	r.Handle("listAdminUsers", http.MethodGet, "/admin/users", a.listUsers, usersManage)
	r.Handle("updateAdminUser", http.MethodPatch, "/admin/users/{userId}", httpx.WithUUID("userId", a.updateUser), usersManage)
	r.Handle("deleteAdminUser", http.MethodDelete, "/admin/users/{userId}", httpx.WithUUID("userId", a.deleteUser), usersManage)
	r.Handle("createAdminInvite", http.MethodPost, "/admin/invites", a.createInvite, usersManage)
	r.Handle("createAdminUserPasskeyLink", http.MethodPost, "/admin/users/{userId}/passkey-link", httpx.WithUUID("userId", a.createPasskeyLink), usersManage)
}

func userNotFound() *httpx.Error { return httpx.NotFound("User not found") }

const maxSearchLength = 100

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) error {
	q := httpx.NewQuery(r)
	query := userListQuery{limit: q.Limit(50, 100)}
	query.search = strings.TrimSpace(q.Get("search"))
	q.Check(utf8.RuneCountInString(query.search) <= maxSearchLength,
		"search", "Must be at most "+strconv.Itoa(maxSearchLength)+" characters")
	if err := q.Err(); err != nil {
		return err
	}
	if raw := q.Get("cursor"); raw != "" {
		after, err := decodeUserCursor(raw)
		if err != nil {
			return err
		}
		query.after = after
	}
	page, err := listUsers(r.Context(), a.Pool, query, a.userViewOptions())
	return httpx.OKResult(w, page, err)
}

func (a *API) userViewOptions() userViewOptions {
	return userViewOptions{
		oidcManagesGroups: a.Identity.OIDCManagesGroups(),
		oidcManagesQuotas: a.Identity.OIDCManagesQuotas(),
		defaultQuota:      a.Identity.DefaultStorageQuotaBytes(),
	}
}

type quotaRuleInput struct {
	Mode  *string                 `json:"mode"`
	Bytes httpx.Optional[float64] `json:"bytes"`
}

func parseQuotaRuleInput(v *httpx.Validator, path string, in quotaRuleInput) (storage.QuotaRule, bool) {
	if !v.Check(in.Mode != nil, path+".mode", "Required") {
		return storage.QuotaRule{}, false
	}
	mode := *in.Mode
	switch mode {
	case storage.QuotaModeInherit, storage.QuotaModeUnlimited:
		if in.Bytes.Set && !in.Bytes.Null {
			v.Add(path+".bytes", "Must be null unless mode is limit")
			return storage.QuotaRule{}, false
		}
		return storage.QuotaRule{Mode: mode}, true
	case storage.QuotaModeLimit:
		if !v.Check(in.Bytes.Set && !in.Bytes.Null, path+".bytes", "Required when mode is limit") {
			return storage.QuotaRule{}, false
		}
		n := in.Bytes.Value
		switch {
		case n != math.Trunc(n):
			v.Add(path+".bytes", "Expected an integer")
			return storage.QuotaRule{}, false
		case n < 1:
			v.Add(path+".bytes", "Must be at least 1")
			return storage.QuotaRule{}, false
		case n > float64(storage.MaxQuotaBytes):
			v.Add(path+".bytes", "Must be at most "+strconv.FormatInt(storage.MaxQuotaBytes, 10))
			return storage.QuotaRule{}, false
		default:
			return storage.LimitQuotaRule(int64(n)), true
		}
	default:
		v.Add(path+".mode", "Must be one of: inherit, limit, unlimited")
		return storage.QuotaRule{}, false
	}
}

// updateUserRequest is the UpdateAdminUserRequest body.
type updateUserRequest struct {
	GroupIDs             httpx.Optional[[]string]       `json:"groupIds"`
	Status               httpx.Optional[string]         `json:"status"`
	StorageQuotaOverride httpx.Optional[quotaRuleInput] `json:"storageQuotaOverride"`
}

func (req *updateUserRequest) patch(actorPerms auth.PermSet) (identity.AdminUserPatch, error) {
	v := httpx.NewValidator("request body")
	patch := identity.AdminUserPatch{ActorPerms: actorPerms}
	if req.GroupIDs.Set {
		if v.Check(!req.GroupIDs.Null, "groupIds", "Expected an array of UUIDs") {
			for _, id := range req.GroupIDs.Value {
				if !httpx.IsUUID(id) {
					v.Add("groupIds", "Expected UUIDs")
					break
				}
			}
			ids := append([]string(nil), req.GroupIDs.Value...)
			patch.GroupIDs = &ids
		}
	}
	if req.Status.Set {
		if v.Check(!req.Status.Null && (req.Status.Value == identity.StatusActive || req.Status.Value == identity.StatusDisabled),
			"status", "Must be one of: active, disabled") {
			patch.Status = &req.Status.Value
		}
	}
	if req.StorageQuotaOverride.Set {
		if v.Check(!req.StorageQuotaOverride.Null, "storageQuotaOverride", "Expected an object") {
			if parsed, ok := parseQuotaRuleInput(v, "storageQuotaOverride", req.StorageQuotaOverride.Value); ok {
				patch.StorageQuotaOverride = &parsed
			}
		}
	}
	if err := v.Err(); err != nil {
		return patch, err
	}
	if !req.GroupIDs.Set && !req.Status.Set && !req.StorageQuotaOverride.Set {
		return patch, httpx.ValidationFailed("request body", httpx.Issue{Message: "No updates provided"})
	}
	return patch, nil
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request, id string) error {
	var req updateUserRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return err
	}
	patch, err := req.patch(auth.EffectivePerms(r))
	if err != nil {
		return err
	}

	ctx := r.Context()
	found, err := a.Identity.UpdateUserAsAdmin(ctx, id, patch)
	if err != nil {
		return err
	}
	if !found {
		return userNotFound()
	}

	user, err := getUser(ctx, a.Pool, id, a.userViewOptions())
	if err != nil {
		return err
	}
	if user == nil {
		// Deleted between the update and the read.
		return userNotFound()
	}
	return httpx.OK(w, user)
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, id string) error {
	found, allowed, err := a.Identity.CanManageUser(r.Context(), auth.EffectivePerms(r), id)
	if err != nil {
		return err
	}
	if !found {
		return userNotFound()
	}
	if !allowed {
		return httpx.Forbidden()
	}
	// Deleting an account with many clips takes a while. A deletion that
	// has started finishes even if the admin's request goes away; it is
	// shared with any concurrent request anyway.
	found, err = a.Accounts.DeleteUserAccount(context.WithoutCancel(r.Context()), id, identity.DisabledByAdministrator)
	if err != nil {
		return err
	}
	if !found {
		return userNotFound()
	}
	return httpx.NoContent(w)
}

func (a *API) createInvite(w http.ResponseWriter, r *http.Request) error {
	link, err := a.Identity.CreateInvite(r.Context())
	if err != nil {
		return err
	}
	return httpx.Created(w, link)
}

// The route checks the id first. The service checks passkeys_disabled before looking up the user.
func (a *API) createPasskeyLink(w http.ResponseWriter, r *http.Request, id string) error {
	found, allowed, err := a.Identity.CanManageUser(r.Context(), auth.EffectivePerms(r), id)
	if err != nil {
		return err
	}
	if found && !allowed {
		return httpx.Forbidden()
	}
	link, err := a.Identity.CreateAccountPasskeyLink(r.Context(), id)
	return httpx.OKResult(w, link, err)
}
