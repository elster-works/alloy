package securityapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type apiTokenSummary struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	TokenPrefix          string   `json:"tokenPrefix"`
	Permissions          []string `json:"permissions"`
	EffectivePermissions []string `json:"effectivePermissions"`
	ExpiresAt            *string  `json:"expiresAt"`
	LastUsedAt           *string  `json:"lastUsedAt"`
}

type createdAPIToken struct {
	Token string          `json:"token"`
	Item  apiTokenSummary `json:"item"`
}

func TestPersonalAPITokenLimit(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	// Expired tokens still occupy a slot until revoked.
	f.Exec(`insert into api_token (user_id, name, token_prefix, token_hash, permissions, expires_at)
		select $1, 'Expired', 'funkbild_pat_test', 'hash-' || i, array['clips:read'], now() - interval '1 day'
		from generate_series(1, $2::int) as i`, m.user.ID, auth.MaxAPITokensPerUser-1)

	const path = "/api/v1/me/tokens"
	body := map[string]any{"name": "Script", "permissions": []string{auth.PermClipsRead}}
	spectest.Check(t, m.client.Do("POST", path, body).Expect(t, 201), "createMyToken")
	spectest.CheckError(t, m.client.Do("POST", path, body), "createMyToken", 409, "api_token_limit_reached")

	var list struct {
		Items     []apiTokenSummary `json:"items"`
		MaxTokens int               `json:"maxTokens"`
	}
	spectest.Check(t, m.client.Get(path).Expect(t, 200), "listMyTokens").JSON(t, &list)
	if list.MaxTokens != auth.MaxAPITokensPerUser || len(list.Items) != list.MaxTokens {
		t.Fatalf("got %d tokens, reported limit %d", len(list.Items), list.MaxTokens)
	}
	spectest.Check(t, m.client.Do("DELETE", path+"/"+list.Items[1].ID, nil).Expect(t, 204), "revokeMyToken")
	spectest.Check(t, m.client.Do("POST", path, body).Expect(t, 201), "createMyToken")
}

func TestPersonalAPITokensLifecycle(t *testing.T) {
	f := newFixture(t)
	m := f.member()

	// Empty initially.
	res := spectest.Check(t, m.client.Get("/api/v1/me/tokens").Expect(t, 200), "listMyTokens")
	if items := testutil.ReadItems[apiTokenSummary](t, res); len(items) != 0 {
		t.Fatalf("initial tokens = %+v", items)
	}

	// Member cannot mint a token with permissions they don't hold.
	spectest.CheckError(t, m.client.Do("POST", "/api/v1/me/tokens", map[string]any{
		"name":        "Too strong",
		"permissions": []string{auth.PermInstanceManage},
	}), "createMyToken", 403, "forbidden")

	// Create a valid scoped token with a 30-day expiry.
	var created createdAPIToken
	spectest.Check(t, m.client.Do("POST", "/api/v1/me/tokens", map[string]any{
		"name":          "OBS Uploader",
		"permissions":   []string{auth.PermClipsUploadDraft, auth.PermClipsRead},
		"expiresInDays": 30,
	}).Expect(t, 201), "createMyToken").JSON(t, &created)
	if !strings.HasPrefix(created.Token, auth.APITokenPrefix) ||
		created.Item.Name != "OBS Uploader" ||
		created.Item.ExpiresAt == nil ||
		!slices.Equal(created.Item.Permissions, []string{auth.PermClipsRead, auth.PermClipsUploadDraft}) {
		t.Fatalf("created token = %+v", created)
	}

	// Personal API token cannot call browser-only security endpoints (no escalation).
	pat := *f.Client
	pat.Header = http.Header{"Authorization": {"Bearer " + created.Token}}
	spectest.CheckError(t, pat.Get("/api/v1/me/tokens"), "listMyTokens", 401, "unauthorized")
	spectest.CheckError(t, pat.Get("/api/v1/me/sessions"), "listMySessions", 401, "unauthorized")

	// Signing out other sessions leaves personal API tokens intact.
	spectest.Check(t, m.client.Do("DELETE", "/api/v1/me/sessions", nil).Expect(t, 204), "revokeMyOtherSessions")
	res = spectest.Check(t, m.client.Get("/api/v1/me/tokens").Expect(t, 200), "listMyTokens")
	if items := testutil.ReadItems[apiTokenSummary](t, res); len(items) != 1 || items[0].ID != created.Item.ID {
		t.Fatalf("tokens after revokeMyOtherSessions = %+v", items)
	}

	// Revoke token.
	spectest.Check(t, m.client.Do("DELETE", "/api/v1/me/tokens/"+created.Item.ID, nil).Expect(t, 204), "revokeMyToken")
	spectest.CheckError(t, m.client.Do("DELETE", "/api/v1/me/tokens/"+created.Item.ID, nil), "revokeMyToken", 404, "not_found")
}
