package meapi_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestGetMe(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{Username: "alice", DisplayName: "Alice"})

	res := spectest.Check(t, client.Get("/api/v1/me").Expect(t, 200), "getMe")
	got := testutil.ReadJSON[identity.AuthUser](t, res)
	if got.ID != user.ID || got.Username != "alice" || got.DisplayName == nil || *got.DisplayName != "Alice" {
		t.Fatalf("unexpected me: %+v", got)
	}

	// Null clears displayName consistently with other nullable PATCH fields.
	res = spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{"displayName": nil}).Expect(t, 200), "updateMe")
	res.JSON(t, &got)
	if got.DisplayName != nil {
		t.Fatalf("null displayName did not clear: %v", *got.DisplayName)
	}

	spectest.Check(t, f.Client.Get("/api/v1/me").Expect(t, 401), "getMe")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Get("/api/v1/me").Expect(t, 403), "getMe")
}

func TestListMyClips(t *testing.T) {
	f := newFixture(t, nil)
	alice, aliceClient := f.NewUser(testutil.UserOptions{Username: "alice"})
	bob, _ := f.NewUser(testutil.UserOptions{Username: "bob"})
	_, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})

	now := time.Now().UTC().Truncate(time.Millisecond)
	vid := f.insertClip(alice.ID, "Clutch ace", "clips/v1/source.mp4", "video/mp4", 100, now)
	f.Exec(`update clip set privacy = 'private' where id = $1`, vid)
	img := f.insertClip(alice.ID, "Victory shot", "clips/i1/source.png", "image/png", 50, now.Add(-time.Minute))
	f.Exec(`update clip set media_kind = 'image' where id = $1`, img)
	f.insertClip(bob.ID, "Bob clip", "clips/b1/source.mp4", "video/mp4", 100, now)

	res := spectest.Check(t, aliceClient.Get("/api/v1/me/clips?privacy=private&q=clutch").Expect(t, 200), "listMyClips")
	if ids := testutil.ItemIDs(t, res); len(ids) != 1 || ids[0] != vid {
		t.Fatalf("filtered private items = %v, want [%s]", ids, vid)
	}

	res = spectest.Check(t, aliceClient.Get("/api/v1/me/clips?media=image").Expect(t, 200), "listMyClips")
	if ids := testutil.ItemIDs(t, res); len(ids) != 1 || ids[0] != img {
		t.Fatalf("image items = %v, want [%s]", ids, img)
	}

	future := url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	res = spectest.Check(t, aliceClient.Get("/api/v1/me/clips?updatedSince="+future).Expect(t, 200), "listMyClips")
	if ids := testutil.ItemIDs(t, res); len(ids) != 0 {
		t.Fatalf("future updatedSince returned %v", ids)
	}

	spectest.Check(t, f.Client.Get("/api/v1/me/clips").Expect(t, 401), "listMyClips")
	spectest.Check(t, disabledClient.Get("/api/v1/me/clips").Expect(t, 403), "listMyClips")
}

func TestUpdateMe(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{Username: "alice"})
	testutil.CreateUser(t, f.Pool, testutil.UserOptions{Username: "Bob"})

	res := spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{
		"username": "  alice2 ", "displayName": " Alice ", "clipAnnouncementsEnabled": false,
	}).Expect(t, 200), "updateMe")
	got := testutil.ReadJSON[identity.AuthUser](t, res)
	if got.Username != "alice2" || got.DisplayName == nil || *got.DisplayName != "Alice" || got.ClipAnnouncementsEnabled {
		t.Fatalf("unexpected user: %+v", got)
	}
	if !time.Time(got.UpdatedAt).After(user.UpdatedAt) {
		t.Fatal("updatedAt not bumped")
	}

	// Name limits count code points.
	res = spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{
		"username": strings.Repeat("😀", 24), "displayName": strings.Repeat("😀", 48),
	}).Expect(t, 200), "updateMe")
	res.JSON(t, &got)
	if got.Username != strings.Repeat("😀", 24) || *got.DisplayName != strings.Repeat("😀", 48) {
		t.Fatalf("emoji names: %+v", got)
	}

	// An empty display name clears it.
	res = spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{"displayName": "   "}).Expect(t, 200), "updateMe")
	res.JSON(t, &got)
	if got.DisplayName != nil {
		t.Fatalf("display name not cleared: %v", *got.DisplayName)
	}

	cases := []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"taken, ignoring case", map[string]any{"username": "bob"}, 409, "username_taken"},
		{"reserved", map[string]any{"username": "ME"}, 400, "invalid_username"},
		{"blank after trim", map[string]any{"username": " "}, 400, "invalid_username"},
		{"slash", map[string]any{"username": "a/b"}, 400, "invalid_username"},
		{"display control", map[string]any{"displayName": "a\u0007b"}, 400, "invalid_display_name"},
		{"username too long", map[string]any{"username": strings.Repeat("a", 25)}, 400, "validation_failed"},
		{"display too long", map[string]any{"displayName": strings.Repeat("a", 49)}, 400, "validation_failed"},
		{"null username", map[string]any{"username": nil}, 400, "validation_failed"},
		{"wrong type", map[string]any{"clipAnnouncementsEnabled": "yes"}, 400, "validation_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := spectest.Check(t, client.Do("PATCH", "/api/v1/me", tc.body).Expect(t, tc.status), "updateMe")
			if res.ErrorCode() != tc.code {
				t.Fatalf("code %q, want %q", res.ErrorCode(), tc.code)
			}
		})
	}

	spectest.Check(t, f.Client.Do("PATCH", "/api/v1/me", map[string]any{}).Expect(t, 401), "updateMe")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("PATCH", "/api/v1/me", map[string]any{}).Expect(t, 403), "updateMe")
}

func TestUpdateMeUsernameManaged(t *testing.T) {
	f := newFixture(t, map[string]string{
		"FUNKBILD_OIDC_ENABLED":          "true",
		"FUNKBILD_OIDC_CLIENT_ID":        "funkbild",
		"FUNKBILD_OIDC_CLIENT_SECRET":    "secret",
		"FUNKBILD_OIDC_ISSUER_URL":       identitytest.Issuer,
		"FUNKBILD_OIDC_MANAGE_USERNAMES": "true",
	})
	if !f.config.OIDCUsable() {
		t.Fatal("OIDC not usable in this fixture")
	}
	user, client := f.NewUser(testutil.UserOptions{Username: "managed"})
	identitytest.Link(t, f.Pool, user.ID, "managed")

	res := spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{"username": "other"}).Expect(t, 400), "updateMe")
	if res.ErrorCode() != "username_managed" {
		t.Fatalf("code %q", res.ErrorCode())
	}
	// Resending the current username is not a change.
	spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{"username": "managed", "displayName": "M"}).Expect(t, 200), "updateMe")
}

func TestUpdateAndDeleteShareRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	_, client := f.NewUser(testutil.UserOptions{})
	for range 30 {
		client.Do("PATCH", "/api/v1/me", map[string]any{}).Expect(t, 200)
	}
	spectest.Check(t, client.Do("DELETE", "/api/v1/me", nil).Expect(t, 429), "deleteMe")
	res := spectest.Check(t, client.Do("PATCH", "/api/v1/me", map[string]any{}).Expect(t, 429), "updateMe")
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestThemePreferences(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})

	res := spectest.Check(t, client.Do("PUT", "/api/v1/me/theme", spectest.Request(t, "updateMyThemePreferences",
		map[string]any{"mode": "dark", "light": "funkbild", "dark": "custom-1a2b3c4d:dark"})).Expect(t, 200), "updateMyThemePreferences")
	got := testutil.ReadJSON[identity.AuthUser](t, res)
	var prefs map[string]string
	if err := json.Unmarshal(got.ThemePreferences, &prefs); err != nil || len(prefs) != 3 ||
		prefs["mode"] != "dark" || prefs["light"] != "funkbild" || prefs["dark"] != "custom-1a2b3c4d:dark" {
		t.Fatalf("theme preferences: %s", got.ThemePreferences)
	}
	// The theme does not move the avatar/banner revision.
	if !time.Time(got.UpdatedAt).Equal(user.UpdatedAt.Truncate(time.Millisecond)) {
		t.Fatalf("updatedAt moved: %v -> %v", user.UpdatedAt, time.Time(got.UpdatedAt))
	}

	for _, body := range []map[string]any{
		{"mode": "auto", "light": "a", "dark": "b"},
		{"mode": "dark", "light": "Upper", "dark": "b"},
		{"mode": "dark", "light": "a"},
	} {
		res := spectest.Check(t, client.Do("PUT", "/api/v1/me/theme", body).Expect(t, 400), "updateMyThemePreferences")
		if res.ErrorCode() != "validation_failed" {
			t.Fatalf("code %q", res.ErrorCode())
		}
	}
	spectest.Check(t, f.Client.Do("PUT", "/api/v1/me/theme", map[string]any{}).Expect(t, 401), "updateMyThemePreferences")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("PUT", "/api/v1/me/theme", map[string]any{}).Expect(t, 403), "updateMyThemePreferences")
}

func themeBody(name string, variantIDs ...string) map[string]any {
	variants := []map[string]any{}
	for _, id := range variantIDs {
		variants = append(variants, map[string]any{
			"id": id, "name": nil, "appearance": "dark",
			"colors": map[string]any{"background": "#101010", "accent": "#ff8800"},
		})
	}
	return map[string]any{"name": name, "variants": variants, "guided": true}
}

func TestThemes(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})

	res := spectest.Check(t, client.Get("/api/v1/me/themes").Expect(t, 200), "listMyThemes")
	if strings.TrimSpace(string(res.Body)) != `{"items":[]}` {
		t.Fatalf("empty list: %s", res.Body)
	}

	body := themeBody("  Night  ", "dark", "dim")
	body["variants"].([]map[string]any)[1]["name"] = " Dim "
	res = spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/custom-0000aaaa",
		spectest.Request(t, "saveMyTheme", body)).Expect(t, 200), "saveMyTheme")
	if !strings.Contains(string(res.Body), `"name":"Night"`) || !strings.Contains(string(res.Body), `"name":"Dim"`) {
		t.Fatalf("strings not trimmed: %s", res.Body)
	}
	spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/custom-0000bbbb", themeBody("Day", "light")).Expect(t, 200), "saveMyTheme")
	// Replacing keeps the position.
	spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/custom-0000aaaa", themeBody("Night 2", "dark")).Expect(t, 200), "saveMyTheme")

	// A stored theme that no longer fits the schema is left out.
	f.Exec(`insert into user_theme (user_id, id, name, variants, guided, created_at)
		values ($1, 'custom-0000cccc', 'Old', '[{"id":"x","name":null,"appearance":"dark","colors":{"renamedRole":"#000000"}}]', false, now() + interval '1 hour')`, user.ID)

	res = spectest.Check(t, client.Get("/api/v1/me/themes").Expect(t, 200), "listMyThemes")
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	res.JSON(t, &list)
	if len(list.Items) != 2 || list.Items[0].ID != "custom-0000aaaa" || list.Items[0].Name != "Night 2" || list.Items[1].ID != "custom-0000bbbb" {
		t.Fatalf("list: %+v", list.Items)
	}

	invalid := []struct {
		name string
		path string
		body map[string]any
	}{
		{"duplicate variant ids", "custom-0000dddd", themeBody("Dup", "a", "a")},
		{"no variants", "custom-0000dddd", themeBody("None")},
		{"blank name", "custom-0000dddd", themeBody("   ", "a")},
		{"unknown role", "custom-0000dddd", map[string]any{"name": "X", "guided": false, "variants": []any{
			map[string]any{"id": "a", "name": nil, "appearance": "dark", "colors": map[string]any{"nope": "#000000"}}}}},
		{"uppercase color", "custom-0000dddd", map[string]any{"name": "X", "guided": false, "variants": []any{
			map[string]any{"id": "a", "name": nil, "appearance": "dark", "colors": map[string]any{"text": "#FFFFFF"}}}}},
		{"bad id", "custom-XYZ", themeBody("X", "a")},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			res := spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/"+tc.path, tc.body).Expect(t, 400), "saveMyTheme")
			if res.ErrorCode() != "validation_failed" {
				t.Fatalf("code %q", res.ErrorCode())
			}
		})
	}

	spectest.Check(t, client.Do("DELETE", "/api/v1/me/themes/custom-0000bbbb", nil).Expect(t, 204), "deleteMyTheme")
	spectest.Check(t, client.Do("DELETE", "/api/v1/me/themes/custom-0000bbbb", nil).Expect(t, 204), "deleteMyTheme")
	spectest.Check(t, client.Do("DELETE", "/api/v1/me/themes/nope", nil).Expect(t, 400), "deleteMyTheme")

	for _, op := range []struct{ method, path, id string }{
		{"GET", "/api/v1/me/themes", "listMyThemes"},
		{"PUT", "/api/v1/me/themes/custom-0000aaaa", "saveMyTheme"},
		{"DELETE", "/api/v1/me/themes/custom-0000aaaa", "deleteMyTheme"},
	} {
		spectest.Check(t, f.Client.Do(op.method, op.path, nil).Expect(t, 401), op.id)
	}
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Get("/api/v1/me/themes").Expect(t, 403), "listMyThemes")
	spectest.Check(t, disabled.Do("PUT", "/api/v1/me/themes/custom-0000aaaa", themeBody("X", "a")).Expect(t, 403), "saveMyTheme")
	spectest.Check(t, disabled.Do("DELETE", "/api/v1/me/themes/custom-0000aaaa", nil).Expect(t, 403), "deleteMyTheme")
}

func TestThemeLimit(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})
	f.Exec(`insert into user_theme (user_id, id, name, variants)
		select $1, 'custom-' || lpad(to_hex(i), 8, '0'), 'T',
			'[{"id":"a","name":null,"appearance":"dark","colors":{}}]'
		from generate_series(1, 50) as i`, user.ID)

	res := spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/custom-ffffffff", themeBody("New", "a")).Expect(t, 409), "saveMyTheme")
	if res.ErrorCode() != "theme_limit_reached" {
		t.Fatalf("code %q", res.ErrorCode())
	}
	// Replacing an existing theme still works at the limit.
	spectest.Check(t, client.Do("PUT", "/api/v1/me/themes/custom-00000001", themeBody("Changed", "a")).Expect(t, 200), "saveMyTheme")
	res = spectest.Check(t, client.Get("/api/v1/me/themes").Expect(t, 200), "listMyThemes")
	if n := strings.Count(string(res.Body), `"guided"`); n != 50 {
		t.Fatalf("listed %d themes", n)
	}
}

func TestThemeRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	_, client := f.NewUser(testutil.UserOptions{})
	_, other := f.NewUser(testutil.UserOptions{})
	paths := []struct{ method, path, op string }{
		{"DELETE", "/api/v1/me/themes/custom-00000001", "deleteMyTheme"},
		{"PUT", "/api/v1/me/theme", "updateMyThemePreferences"},
		{"PUT", "/api/v1/me/themes/custom-00000001", "saveMyTheme"},
	}
	for i := range 120 {
		// The three operations share one bucket.
		op := paths[i%len(paths)]
		var body any
		switch op.op {
		case "updateMyThemePreferences":
			body = map[string]any{"mode": "system", "light": "a", "dark": "b"}
		case "saveMyTheme":
			body = themeBody("T", "a")
		}
		if res := client.Do(op.method, op.path, body); res.StatusCode >= 300 {
			t.Fatalf("request %d (%s): status %d", i, op.op, res.StatusCode)
		}
	}
	for _, op := range paths {
		spectest.Check(t, client.Do(op.method, op.path, map[string]any{}).Expect(t, 429), op.op)
	}
	// Reads are not limited, and the bucket is per user.
	spectest.Check(t, client.Get("/api/v1/me/themes").Expect(t, 200), "listMyThemes")
	spectest.Check(t, other.Do("DELETE", "/api/v1/me/themes/custom-00000001", nil).Expect(t, 204), "deleteMyTheme")
}

func TestGetMyStorage(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})
	f.Exec(`update "user" set storage_quota_mode = 'limit', storage_quota_bytes = 1000000 where id = $1`, user.ID)
	now := time.Now()
	f.insertClip(user.ID, "a", "k/a.mp4", "video/mp4", 1000, now)
	f.insertClip(user.ID, "b", "k/b.mp4", "video/mp4", 234, now)
	failed := f.insertClip(user.ID, "c", "k/c.mp4", "video/mp4", 5000, now)
	f.Exec(`update clip set status = 'failed' where id = $1`, failed)

	// The failed clip still has its source, until it is deleted.
	for _, want := range []string{`{"usedBytes":6234,"quotaBytes":1000000}`, `{"usedBytes":1234,"quotaBytes":1000000}`} {
		res := spectest.Check(t, client.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage")
		if got := strings.TrimSpace(string(res.Body)); got != want {
			t.Fatalf("storage: %s, want %s", got, want)
		}
		f.Exec(`delete from clip where id = $1`, failed)
	}
	_, unlimited := f.NewUser(testutil.UserOptions{})
	res := spectest.Check(t, unlimited.Get("/api/v1/me/storage").Expect(t, 200), "getMyStorage")
	if got := strings.TrimSpace(string(res.Body)); got != `{"usedBytes":0,"quotaBytes":null}` {
		t.Fatalf("storage: %s", got)
	}
	spectest.Check(t, f.Client.Get("/api/v1/me/storage").Expect(t, 401), "getMyStorage")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Get("/api/v1/me/storage").Expect(t, 403), "getMyStorage")
}

func TestDisableMe(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})
	testutil.SessionCookie(t, f.Pool, user.ID) // a second device

	res := spectest.Check(t, client.Do("POST", "/api/v1/me/disable", nil).Expect(t, 200), "disableMe")
	cleared := clearedCookies(res)
	for _, name := range []string{"funkbild_session", "funkbild_is_authenticated", "funkbild_account_reactivation"} {
		if !cleared[name] {
			t.Fatalf("cookie %s not cleared: %v", name, res.Header.Values("Set-Cookie"))
		}
	}
	if n := f.Count(`select count(*) from auth_session where user_id = $1`, user.ID); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
	if n := f.Count(`select count(*) from "user" where id = $1 and status = 'disabled' and admin_suspended_at is null`, user.ID); n != 1 {
		t.Fatal("account not self-disabled")
	}

	// The only admin cannot lock everyone out.
	admin, adminClient := f.NewUser(testutil.UserOptions{Role: "admin"})
	res = spectest.Check(t, adminClient.Do("POST", "/api/v1/me/disable", nil).Expect(t, 400), "disableMe")
	if res.ErrorCode() != "last_admin_sign_in" {
		t.Fatalf("code %q", res.ErrorCode())
	}
	if n := f.Count(`select count(*) from "user" where id = $1 and status = 'active'`, admin.ID); n != 1 {
		t.Fatal("admin was disabled")
	}

	spectest.Check(t, f.Client.Do("POST", "/api/v1/me/disable", nil).Expect(t, 401), "disableMe")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("POST", "/api/v1/me/disable", nil).Expect(t, 403), "disableMe")
}

func TestReactivateMe(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, client.Do("POST", "/api/v1/me/reactivate", nil).Expect(t, 204), "reactivateMe")
	if n := f.Count(`select count(*) from "user" where id = $1 and status = 'active' and disabled_at is null`, user.ID); n != 1 {
		t.Fatal("not reactivated")
	}
	// Already active: a no-op that still answers 204.
	spectest.Check(t, client.Do("POST", "/api/v1/me/reactivate", nil).Expect(t, 204), "reactivateMe")

	suspended, suspendedClient := f.NewUser(testutil.UserOptions{Status: "disabled"})
	f.Exec(`update "user" set admin_suspended_at = now() where id = $1`, suspended.ID)
	res := spectest.Check(t, suspendedClient.Do("POST", "/api/v1/me/reactivate", nil).Expect(t, 403), "reactivateMe")
	if res.ErrorCode() != "account_banned" {
		t.Fatalf("code %q", res.ErrorCode())
	}
	spectest.Check(t, f.Client.Do("POST", "/api/v1/me/reactivate", nil).Expect(t, 401), "reactivateMe")
}

func TestDeleteMyClipsPermissions(t *testing.T) {
	f := newFixture(t, nil)
	const path = "/api/v1/me/clips"
	viewer, browser := f.NewUser(testutil.UserOptions{Groups: []string{"viewer"}})
	f.insertClip(viewer.ID, "viewer", "", "", 0, time.Now())
	spectest.CheckError(t, browser.Do("DELETE", path, nil), "deleteMyClips", 403, "forbidden")

	// Even a valid delete grant cannot authorize a whole-library wipe.
	member := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	f.insertClip(member.ID, "member", "", "", 0, time.Now())
	sessions := testutil.Sessions(f.Pool)
	perms, _ := auth.ParsePermSet([]string{auth.PermClipsDelete})
	pat, _, err := sessions.CreateAPIToken(t.Context(), member.ID, testutil.WebSession(t, f.Pool, member.ID), "script", perms, nil)
	testutil.NoError(t, err)
	req := httptest.NewRequest("GET", "/", nil)
	_, web, err := sessions.Create(t.Context(), req, member.ID)
	testutil.NoError(t, err)
	device, _, err := sessions.CreateDevice(t.Context(), req, member.ID, auth.DeviceGrant{
		BrowserSessionID: web.Session.ID, DeviceName: "desktop", Perms: perms,
	})
	testutil.NoError(t, err)
	for _, token := range []string{pat, device} {
		f.Client.Get("/api/v1/me", "Authorization", "Bearer "+token).Expect(t, 200)
		spectest.CheckError(t, f.Client.Do("DELETE", path, nil, "Authorization", "Bearer "+token), "deleteMyClips", 401, "unauthorized")
	}
	if n := f.Count(`select count(*) from clip where author_id in ($1, $2)`, viewer.ID, member.ID); n != 2 {
		t.Fatal("a denied request deleted clips")
	}

	f.Exec(`insert into permission_group (slug, name, permissions) values ('mod-only', 'Mod only', array['clips:moderate'])`)
	mod, modBrowser := f.NewUser(testutil.UserOptions{Groups: []string{"mod-only"}})
	f.insertClip(mod.ID, "moderator", "", "", 0, time.Now())
	spectest.Check(t, modBrowser.Do("DELETE", path, nil).Expect(t, 200), "deleteMyClips")
	if n := f.Count(`select count(*) from clip where author_id = $1`, mod.ID); n != 0 {
		t.Fatal("moderator's clip was not deleted")
	}
}

func TestDeleteMyClips(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})
	other, _ := f.NewUser(testutil.UserOptions{})
	base := time.Now().Add(-time.Hour)
	var ids []string
	for i := range 3 {
		ids = append(ids, f.insertClip(user.ID, fmt.Sprint(i), "", "", 0, base.Add(time.Duration(i)*time.Minute)))
	}
	f.insertClip(other.ID, "theirs", "", "", 0, base)

	res := spectest.Check(t, client.Do("DELETE", "/api/v1/me/clips?limit=2", nil).Expect(t, 200), "deleteMyClips")
	if got := strings.TrimSpace(string(res.Body)); got != `{"deleted":2,"hasMore":true}` {
		t.Fatalf("first batch: %s", got)
	}
	if _, calls := f.media.Snapshot(); len(calls) != 2 || calls[0] != ids[0] || calls[1] != ids[1] {
		t.Fatalf("deleted %v, want oldest first %v", calls, ids[:2])
	}
	res = spectest.Check(t, client.Do("DELETE", "/api/v1/me/clips", nil).Expect(t, 200), "deleteMyClips")
	if got := strings.TrimSpace(string(res.Body)); got != `{"deleted":1,"hasMore":false}` {
		t.Fatalf("second batch: %s", got)
	}
	res = spectest.Check(t, client.Do("DELETE", "/api/v1/me/clips", nil).Expect(t, 200), "deleteMyClips")
	if got := strings.TrimSpace(string(res.Body)); got != `{"deleted":0,"hasMore":false}` {
		t.Fatalf("empty batch: %s", got)
	}
	if n := f.Count(`select count(*) from clip where author_id = $1`, other.ID); n != 1 {
		t.Fatal("another user's clip was deleted")
	}

	for _, limit := range []string{"0", "101", "x"} {
		spectest.Check(t, client.Do("DELETE", "/api/v1/me/clips?limit="+limit, nil).Expect(t, 400), "deleteMyClips")
	}
	spectest.Check(t, f.Client.Do("DELETE", "/api/v1/me/clips", nil).Expect(t, 401), "deleteMyClips")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("DELETE", "/api/v1/me/clips", nil).Expect(t, 403), "deleteMyClips")
}
