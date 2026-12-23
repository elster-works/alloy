package webhooksapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elster-works/funkbild/server/internal/api/webhooksapi"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webhooks"
)

type fixture struct {
	admin, user, anon *testutil.Client
	endpoint          *httptest.Server
	status            *atomic.Int32
}

func setup(t *testing.T) fixture {
	t.Helper()
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	service := webhooks.New(webhooks.Options{Pool: pool, PublicServerURL: "https://funkbild.example", Log: logx.Discard()})
	t.Cleanup(service.Stop)
	r := httpx.NewRouter("/api/v1")
	webhooksapi.API{Sessions: sessions, Webhooks: service}.Register(r)

	status := new(atomic.Int32)
	status.Store(http.StatusNoContent)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		code := int(status.Load())
		w.WriteHeader(code)
		if code >= 400 {
			w.Write([]byte("nope")) //nolint:errcheck
		}
	}))
	t.Cleanup(endpoint.Close)

	site := testutil.ServeSite(t, pool, sessions.Attach(r))
	_, admin := site.NewUser(testutil.UserOptions{Role: "admin"})
	_, user := site.NewUser(testutil.UserOptions{})
	return fixture{admin: admin, user: user, anon: site.Client, endpoint: endpoint, status: status}
}

type wireWebhook struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Name      string `json:"name"`
	SecretSet bool   `json:"secretSet"`
	Enabled   bool   `json:"enabled"`
}

func create(t *testing.T, f fixture, body map[string]any) wireWebhook {
	t.Helper()
	res := f.admin.Do("POST", "/api/v1/admin/webhooks", spectest.Request(t, "createAdminWebhook", body))
	spectest.Check(t, res.Expect(t, 201), "createAdminWebhook")
	return testutil.ReadJSON[wireWebhook](t, res)
}

func TestListAdminWebhooks(t *testing.T) {
	f := setup(t)
	res := spectest.Check(t, f.admin.Get("/api/v1/admin/webhooks").Expect(t, 200), "listAdminWebhooks")
	if !strings.Contains(string(res.Body), `"items":[]`) {
		t.Fatalf("empty list body %s", res.Body)
	}
	first := create(t, f, map[string]any{"name": "a", "provider": "generic", "url": f.endpoint.URL})
	second := create(t, f, map[string]any{"name": "b", "provider": "discord", "url": "https://discord.com/api/webhooks/1/tok"})

	res = spectest.Check(t, f.admin.Get("/api/v1/admin/webhooks").Expect(t, 200), "listAdminWebhooks")
	ids := testutil.ItemIDs(t, res)
	if len(ids) != 2 || ids[0] != second.ID || ids[1] != first.ID {
		t.Fatalf("not newest first: %v", ids)
	}
	if strings.Contains(string(res.Body), "tok") {
		t.Fatalf("token leaked: %s", res.Body)
	}

	spectest.Check(t, f.anon.Get("/api/v1/admin/webhooks").Expect(t, 401), "listAdminWebhooks")
	spectest.Check(t, f.user.Get("/api/v1/admin/webhooks").Expect(t, 403), "listAdminWebhooks")
}

func TestCreateAdminWebhook(t *testing.T) {
	f := setup(t)
	generic := create(t, f, map[string]any{
		"name": "  Bot  ", "provider": "generic", "url": " http://10.0.0.5:9000/hook ", "secret": " k ", "enabled": false,
	})
	if generic.Name != "Bot" || generic.URL != "http://10.0.0.5:9000/hook" || !generic.SecretSet || generic.Enabled {
		t.Fatalf("generic %+v", generic)
	}
	discord := create(t, f, map[string]any{
		"name": "d", "provider": "discord", "url": "https://discord.com/api/webhooks/1/tok?thread_id=2", "secret": "   ",
	})
	if discord.URL != "https://discord.com/api/webhooks/1/****?thread_id=2" || discord.SecretSet || !discord.Enabled {
		t.Fatalf("discord %+v", discord)
	}

	res := f.admin.Do("POST", "/api/v1/admin/webhooks", map[string]any{
		"name": "d", "provider": "discord", "url": "https://example.com/api/webhooks/1/tok",
	})
	spectest.Check(t, res.Expect(t, 400), "createAdminWebhook")
	if res.ErrorCode() != "invalid_webhook_url" {
		t.Fatalf("code %s", res.ErrorCode())
	}
	res = f.admin.Do("POST", "/api/v1/admin/webhooks", map[string]any{"name": " ", "provider": "slack", "url": "x"})
	spectest.Check(t, res.Expect(t, 400), "createAdminWebhook")
	if res.ErrorCode() != "validation_failed" {
		t.Fatalf("code %s", res.ErrorCode())
	}
	res = f.admin.Do("POST", "/api/v1/admin/webhooks", map[string]any{
		"name": strings.Repeat("n", 81), "provider": "generic", "url": f.endpoint.URL,
	})
	spectest.Check(t, res.Expect(t, 400), "createAdminWebhook")

	// The limit counts code points.
	named := create(t, f, map[string]any{"name": strings.Repeat("😀", 80), "provider": "generic", "url": f.endpoint.URL, "enabled": false})
	if named.Name != strings.Repeat("😀", 80) {
		t.Fatalf("name %q", named.Name)
	}

	big := `{"name":"x","provider":"generic","url":"http://a","secret":"` + strings.Repeat("a", 1<<20) + `"}`
	res = f.admin.Do("POST", "/api/v1/admin/webhooks", strings.NewReader(big), "Content-Type", "application/json")
	spectest.Check(t, res.Expect(t, 413), "createAdminWebhook")

	body := map[string]any{"name": "x", "provider": "generic", "url": "http://a"}
	spectest.Check(t, f.anon.Do("POST", "/api/v1/admin/webhooks", body).Expect(t, 401), "createAdminWebhook")
	spectest.Check(t, f.user.Do("POST", "/api/v1/admin/webhooks", body).Expect(t, 403), "createAdminWebhook")
}

func TestUpdateAdminWebhook(t *testing.T) {
	f := setup(t)
	hook := create(t, f, map[string]any{"name": "a", "provider": "generic", "url": f.endpoint.URL, "secret": "k", "enabled": false})
	path := "/api/v1/admin/webhooks/" + strings.ToUpper(hook.ID)

	patch := func(body any) *testutil.Response {
		return f.admin.Do("PATCH", path, body)
	}
	res := spectest.Check(t, patch(spectest.Request(t, "updateAdminWebhook", map[string]any{
		"name": " renamed ", "enabled": true,
	})).Expect(t, 200), "updateAdminWebhook")
	out := testutil.ReadJSON[wireWebhook](t, res)
	if out.Name != "renamed" || !out.Enabled || !out.SecretSet {
		t.Fatalf("after rename %+v", out)
	}
	// Blank removes the secret; absent keeps it.
	res = spectest.Check(t, patch(map[string]any{"secret": " "}).Expect(t, 200), "updateAdminWebhook")
	res.JSON(t, &out)
	if out.SecretSet || out.Name != "renamed" {
		t.Fatalf("after secret clear %+v", out)
	}

	for _, body := range []any{map[string]any{}, map[string]any{"unknown": 1}, map[string]any{"name": nil}, map[string]any{"name": ""}} {
		res = patch(body)
		spectest.Check(t, res.Expect(t, 400), "updateAdminWebhook")
		if res.ErrorCode() != "validation_failed" {
			t.Fatalf("%v: code %s", body, res.ErrorCode())
		}
	}
	res = patch(map[string]any{"url": "gopher://x"})
	spectest.Check(t, res.Expect(t, 400), "updateAdminWebhook")
	if res.ErrorCode() != "invalid_webhook_url" {
		t.Fatalf("code %s", res.ErrorCode())
	}
	res = f.admin.Do("PATCH", "/api/v1/admin/webhooks/not-a-uuid", map[string]any{"name": "x"})
	spectest.Check(t, res, "updateAdminWebhook").ExpectIssue(t, "webhookId")
	res = f.admin.Do("PATCH", "/api/v1/admin/webhooks/00000000-0000-4000-8000-000000000001", map[string]any{"name": "x"})
	spectest.Check(t, res.Expect(t, 404), "updateAdminWebhook")

	big := `{"name":"` + strings.Repeat("a", 1<<20) + `"}`
	res = f.admin.Do("PATCH", path, strings.NewReader(big), "Content-Type", "application/json")
	spectest.Check(t, res.Expect(t, 413), "updateAdminWebhook")

	spectest.Check(t, f.anon.Do("PATCH", path, map[string]any{"name": "x"}).Expect(t, 401), "updateAdminWebhook")
	spectest.Check(t, f.user.Do("PATCH", path, map[string]any{"name": "x"}).Expect(t, 403), "updateAdminWebhook")
}

func TestDeleteAdminWebhook(t *testing.T) {
	f := setup(t)
	hook := create(t, f, map[string]any{"name": "a", "provider": "generic", "url": f.endpoint.URL})
	path := "/api/v1/admin/webhooks/" + hook.ID

	spectest.Check(t, f.anon.Do("DELETE", path, nil).Expect(t, 401), "deleteAdminWebhook")
	spectest.Check(t, f.user.Do("DELETE", path, nil).Expect(t, 403), "deleteAdminWebhook")
	spectest.Check(t, f.admin.Do("DELETE", path, nil).Expect(t, 204), "deleteAdminWebhook")
	spectest.Check(t, f.admin.Do("DELETE", path, nil).Expect(t, 404), "deleteAdminWebhook")
	spectest.Check(t, f.admin.Do("DELETE", "/api/v1/admin/webhooks/x", nil), "deleteAdminWebhook").ExpectIssue(t, "webhookId")
}

func TestTestAdminWebhook(t *testing.T) {
	f := setup(t)
	hook := create(t, f, map[string]any{"name": "a", "provider": "generic", "url": f.endpoint.URL, "enabled": false})
	path := "/api/v1/admin/webhooks/" + hook.ID + "/test"

	res := spectest.Check(t, f.admin.Do("POST", path, nil).Expect(t, 200), "testAdminWebhook")
	if string(res.Body) != `{"ok":true,"status":204,"error":null}`+"\n" {
		t.Fatalf("ok result %s", res.Body)
	}
	f.status.Store(503)
	res = spectest.Check(t, f.admin.Do("POST", path, nil).Expect(t, 200), "testAdminWebhook")
	if string(res.Body) != `{"ok":false,"status":503,"error":"503: nope"}`+"\n" {
		t.Fatalf("failed result %s", res.Body)
	}

	// No response at all: status null and the network error.
	dead := create(t, f, map[string]any{"name": "dead", "provider": "generic", "url": "http://127.0.0.1:1/hook"})
	res = spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/webhooks/"+dead.ID+"/test", nil).Expect(t, 200), "testAdminWebhook")
	if !strings.Contains(string(res.Body), `"ok":false,"status":null,"error":"Webhook request failed`) {
		t.Fatalf("unreachable result %s", res.Body)
	}

	// A test is not recorded on the webhook.
	list := f.admin.Get("/api/v1/admin/webhooks").Expect(t, 200)
	if strings.Contains(string(list.Body), `"lastDeliveryAt":"`) {
		t.Fatalf("test recorded: %s", list.Body)
	}

	spectest.Check(t, f.anon.Do("POST", path, nil).Expect(t, 401), "testAdminWebhook")
	spectest.Check(t, f.user.Do("POST", path, nil).Expect(t, 403), "testAdminWebhook")
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/webhooks/00000000-0000-4000-8000-000000000001/test", nil).Expect(t, 404), "testAdminWebhook")
	spectest.Check(t, f.admin.Do("POST", "/api/v1/admin/webhooks/nope/test", nil), "testAdminWebhook").ExpectIssue(t, "webhookId")
}
