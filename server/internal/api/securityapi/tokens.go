package securityapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

type apiTokenSummary struct {
	ID                   string      `json:"id"`
	Name                 string      `json:"name"`
	TokenPrefix          string      `json:"tokenPrefix"`
	Permissions          []string    `json:"permissions"`
	EffectivePermissions []string    `json:"effectivePermissions"`
	CreatedAt            httpx.Time  `json:"createdAt"`
	LastUsedAt           *httpx.Time `json:"lastUsedAt"`
	ExpiresAt            *httpx.Time `json:"expiresAt"`
}

type apiTokenSummaryList struct {
	Items     []apiTokenSummary `json:"items"`
	MaxTokens int               `json:"maxTokens"`
}

type createAPITokenRequest struct {
	Name          *string             `json:"name"`
	Permissions   []string            `json:"permissions"`
	ExpiresInDays httpx.Optional[int] `json:"expiresInDays"`
}

type createdAPIToken struct {
	Token string          `json:"token"`
	Item  apiTokenSummary `json:"item"`
}

func toAPITokenSummary(row auth.APIToken, userPerms auth.PermSet) apiTokenSummary {
	return apiTokenSummary{
		ID:                   row.ID,
		Name:                 row.Name,
		TokenPrefix:          row.TokenPrefix,
		Permissions:          row.Perms.Names(),
		EffectivePermissions: auth.IntersectPerms(userPerms, row.Perms).Names(),
		CreatedAt:            httpx.Time(row.CreatedAt),
		LastUsedAt:           httpx.TimePtr(row.LastUsedAt),
		ExpiresAt:            httpx.TimePtr(row.ExpiresAt),
	}
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	rows, err := a.Sessions.ListAPITokensForUser(r.Context(), viewer.User.ID)
	if err != nil {
		return err
	}
	items := make([]apiTokenSummary, len(rows))
	for i := range rows {
		items[i] = toAPITokenSummary(rows[i], viewer.User.Perms)
	}
	return httpx.OK(w, apiTokenSummaryList{Items: items, MaxTokens: auth.MaxAPITokensPerUser})
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	var body createAPITokenRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	var name string
	if v.Check(body.Name != nil, "name", "Required") {
		name = auth.CleanLabel(*body.Name)
		v.Check(name != "" && utf8.RuneCountInString(strings.TrimSpace(*body.Name)) <= 64,
			"name", "Must be between 1 and 64 characters")
	}
	var perms auth.PermSet
	if v.Check(len(body.Permissions) > 0, "permissions", "Select at least one permission") {
		var ok bool
		perms, ok = auth.ParsePermSet(body.Permissions)
		v.Check(ok && perms != 0, "permissions", "Contains an unknown permission")
	}
	var expiresAt *time.Time
	if body.ExpiresInDays.Set && !body.ExpiresInDays.Null {
		days := body.ExpiresInDays.Value
		if v.Check(days >= 1 && days <= 3650, "expiresInDays", "Must be between 1 and 3650") {
			t := time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour)
			expiresAt = &t
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	plaintext, created, err := a.Sessions.CreateAPIToken(r.Context(), viewer.User.ID, viewer.Session.ID, name, perms, expiresAt)
	if errors.Is(err, auth.ErrPermissionNotHeld) {
		return httpx.Forbidden()
	}
	if errors.Is(err, auth.ErrTokenLimitReached) {
		return httpx.Conflict(fmt.Sprintf("You have reached the limit of %d API tokens. Revoke a token before creating another.", auth.MaxAPITokensPerUser)).
			WithCode("api_token_limit_reached")
	}
	if errors.Is(err, auth.ErrSessionEnded) {
		return httpx.Unauthorized()
	}
	if errors.Is(err, auth.ErrInactiveAccount) {
		return httpx.Forbidden()
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.Created(w, createdAPIToken{
		Token: plaintext,
		Item:  toAPITokenSummary(created, viewer.User.Perms),
	})
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, id string) error {
	deleted, err := a.Sessions.DeleteAPITokenForUser(r.Context(), auth.ViewerID(r), id)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NotFound("Token not found.")
	}
	return httpx.NoContent(w)
}
