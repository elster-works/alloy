package adminusersapi

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/storage"
)

func (a *API) listGroups(w http.ResponseWriter, r *http.Request) error {
	items, err := a.Identity.ListGroups(r.Context())
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(items))
}

type createGroupRequest struct {
	Slug           *string                        `json:"slug"`
	Name           *string                        `json:"name"`
	Permissions    []string                       `json:"permissions"`
	IsDefault      httpx.Optional[bool]           `json:"isDefault"`
	OIDCClaimValue httpx.Optional[string]         `json:"oidcClaimValue"`
	StorageQuota   httpx.Optional[quotaRuleInput] `json:"storageQuota"`
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request) error {
	var body createGroupRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	var slug, name string
	if v.Check(body.Slug != nil, "slug", "Required") {
		slug = strings.ToLower(strings.TrimSpace(*body.Slug))
		v.Check(identity.GroupSlugPattern.MatchString(slug), "slug", "Must be 1 to 64 lowercase letters, digits, dashes or underscores")
	}
	if v.Check(body.Name != nil, "name", "Required") {
		name = strings.TrimSpace(*body.Name)
		n := utf8.RuneCountInString(name)
		v.Check(n >= 1 && n <= 64, "name", "Must be between 1 and 64 characters")
	}
	if body.Permissions == nil {
		v.Add("permissions", "Required")
	} else if _, ok := auth.ParsePermSet(body.Permissions); !ok {
		v.Add("permissions", "Contains an unknown permission")
	}
	var isDefault bool
	if body.IsDefault.Set {
		if v.Check(!body.IsDefault.Null, "isDefault", "Expected boolean") {
			isDefault = body.IsDefault.Value
		}
	}
	var claimVal *string
	if body.OIDCClaimValue.Set && !body.OIDCClaimValue.Null {
		trimmed := strings.TrimSpace(body.OIDCClaimValue.Value)
		n := utf8.RuneCountInString(trimmed)
		if v.Check(n >= 1 && n <= 128, "oidcClaimValue", "Must be between 1 and 128 characters") {
			claimVal = &trimmed
		}
	}
	quota := storage.InheritQuotaRule()
	if body.StorageQuota.Set {
		if v.Check(!body.StorageQuota.Null, "storageQuota", "Expected an object") {
			if parsed, ok := parseQuotaRuleInput(v, "storageQuota", body.StorageQuota.Value); ok {
				quota = parsed
			}
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	created, err := a.Identity.CreateGroup(r.Context(), identity.CreateGroupInput{
		ActorPerms:     auth.EffectivePerms(r),
		Slug:           slug,
		Name:           name,
		Permissions:    body.Permissions,
		IsDefault:      isDefault,
		OIDCClaimValue: claimVal,
		StorageQuota:   quota,
	})
	if err != nil {
		return err
	}
	return httpx.Created(w, created)
}

type updateGroupRequest struct {
	Name           httpx.Optional[string]         `json:"name"`
	Permissions    httpx.Optional[[]string]       `json:"permissions"`
	IsDefault      httpx.Optional[bool]           `json:"isDefault"`
	OIDCClaimValue httpx.Optional[string]         `json:"oidcClaimValue"`
	StorageQuota   httpx.Optional[quotaRuleInput] `json:"storageQuota"`
}

func (a *API) updateGroup(w http.ResponseWriter, r *http.Request, id string) error {
	var body updateGroupRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	patch := identity.UpdateGroupPatch{ActorPerms: auth.EffectivePerms(r)}
	if body.Name.Set {
		if v.Check(!body.Name.Null, "name", "Expected string") {
			name := strings.TrimSpace(body.Name.Value)
			n := utf8.RuneCountInString(name)
			if v.Check(n >= 1 && n <= 64, "name", "Must be between 1 and 64 characters") {
				patch.Name = &name
			}
		}
	}
	if body.Permissions.Set {
		if v.Check(!body.Permissions.Null, "permissions", "Expected array") {
			if _, ok := auth.ParsePermSet(body.Permissions.Value); v.Check(ok, "permissions", "Contains an unknown permission") {
				perms := append([]string(nil), body.Permissions.Value...)
				patch.Permissions = &perms
			}
		}
	}
	if body.IsDefault.Set {
		if v.Check(!body.IsDefault.Null, "isDefault", "Expected boolean") {
			val := body.IsDefault.Value
			patch.IsDefault = &val
		}
	}
	if body.OIDCClaimValue.Set {
		patch.OIDCClaimValue.Set = true
		if body.OIDCClaimValue.Null {
			patch.OIDCClaimValue.Null = true
		} else {
			trimmed := strings.TrimSpace(body.OIDCClaimValue.Value)
			n := utf8.RuneCountInString(trimmed)
			if v.Check(n >= 1 && n <= 128, "oidcClaimValue", "Must be between 1 and 128 characters") {
				patch.OIDCClaimValue.Value = trimmed
			}
		}
	}
	if body.StorageQuota.Set {
		if v.Check(!body.StorageQuota.Null, "storageQuota", "Expected an object") {
			if parsed, ok := parseQuotaRuleInput(v, "storageQuota", body.StorageQuota.Value); ok {
				patch.StorageQuota = &parsed
			}
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	if !body.Name.Set && !body.Permissions.Set && !body.IsDefault.Set && !body.OIDCClaimValue.Set && !body.StorageQuota.Set {
		return httpx.ValidationFailed("request body", httpx.Issue{Message: "No updates provided"})
	}
	updated, err := a.Identity.UpdateGroup(r.Context(), id, patch)
	if err != nil {
		return err
	}
	if updated == nil {
		return httpx.NotFound("Permission group not found")
	}
	return httpx.OK(w, updated)
}

func (a *API) deleteGroup(w http.ResponseWriter, r *http.Request, id string) error {
	deleted, err := a.Identity.DeleteGroup(r.Context(), auth.EffectivePerms(r), id)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NotFound("Permission group not found")
	}
	return httpx.NoContent(w)
}
