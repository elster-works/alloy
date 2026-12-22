package adminapi_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const unknownGame = "00000000-0000-4000-8000-000000000000"

func adminGame(t *testing.T, res *testutil.Response, op string, status int) games.ListItem {
	t.Helper()
	spectest.Check(t, res.Expect(t, status), op)
	item := testutil.ReadJSON[games.ListItem](t, res)
	return item
}

func TestListAdminGames(t *testing.T) {
	f := newFixture(t)
	const op = "listAdminGames"
	sgdb := f.insertGame("Alpha", "alpha", 11)
	custom := f.insertGame("Zeta", "zeta", 0)
	f.insertClip(f.adminID, &sgdb, "failed", "private", nil)
	f.insertClip(f.adminID, &sgdb, "ready", "public", nil)

	res := spectest.Check(t, f.admin.Get("/api/v1/admin/games").Expect(t, http.StatusOK), op)
	var body struct {
		Items []games.ListItem `json:"items"`
	}
	res.JSON(t, &body)
	if len(body.Items) != 2 || body.Items[0].ID != custom || body.Items[1].ID != sgdb {
		t.Fatalf("order %s", res.Body)
	}
	// Every attached clip counts, whatever its status or privacy.
	if body.Items[1].ClipCount != 2 || body.Items[0].ClipCount != 0 {
		t.Errorf("clip counts %s", res.Body)
	}
}

func TestUpdateAdminGame(t *testing.T) {
	f := newFixture(t)
	const op = "updateAdminGame"
	id := f.insertGame("Alpha", "alpha", 11)
	f.insertGame("Taken", "taken", 0)
	path := "/api/v1/admin/games/" + id

	cases := []struct {
		name  string
		path  string
		body  any
		issue string
	}{
		{"empty body", path, map[string]any{}, ""},
		{"blank name", path, map[string]any{"name": "   "}, "name"},
		{"long slug", path, map[string]any{"slug": strings.Repeat("a", 65)}, "slug"},
		{"bad date", path, map[string]any{"releaseDate": "2024-01-01"}, "releaseDate"},
		{"non-http url", path, map[string]any{"heroUrl": "ftp://example.com/a.png"}, "heroUrl"},
		{"null name", path, map[string]any{"name": nil}, "name"},
		// The body is checked before the lookup.
		{"invalid body, unknown game", "/api/v1/admin/games/" + unknownGame, map[string]any{"iconUrl": "nope"}, "iconUrl"},
		{"malformed id", "/api/v1/admin/games/not-a-uuid", map[string]any{"name": "x"}, "gameId"},
		// The path is checked before the body.
		{"invalid body, malformed id", "/api/v1/admin/games/not-a-uuid", map[string]any{"iconUrl": "nope"}, "gameId"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spectest.Check(t, f.admin.Do(http.MethodPatch, tc.path, tc.body), op).ExpectIssue(t, tc.issue)
		})
	}

	spectest.CheckError(t, f.admin.Do(http.MethodPatch, "/api/v1/admin/games/"+unknownGame, map[string]any{"name": "x"}),
		op, http.StatusNotFound, "not_found")

	// Seconds are optional, although the spec's date-time requires them; so
	// this body skips the spec check.
	item := adminGame(t, f.admin.Do(http.MethodPatch, path, map[string]any{
		"name":        "  Beta  ",
		"slug":        "Taken",
		"releaseDate": "2024-05-06T07:08+02:00",
		"heroUrl":     "https://cdn.example.com/hero.png",
		"logoUrl":     "HTTPS://cdn.example.com/logo.png",
	}), op, http.StatusOK)
	if item.Name != "Beta" || item.Slug != "taken-variant" || item.Source != games.SourceCustom ||
		item.SteamGridDBID == nil || *item.SteamGridDBID != 11 {
		t.Errorf("game %+v", item)
	}
	if item.ReleaseDate == nil || item.ReleaseDate.String() != "2024-05-06T05:08:00.000Z" {
		t.Errorf("release date %v", item.ReleaseDate)
	}
	if item.HeroURL == nil || item.HeroBlurHash == nil || *item.HeroBlurHash != testBlurHash || item.LogoURL == nil {
		t.Errorf("artwork %+v", item)
	}

	item = adminGame(t, f.admin.Do(http.MethodPatch, path,
		spectest.Request(t, op, map[string]any{"releaseDate": nil, "heroUrl": nil})), op, http.StatusOK)
	if item.ReleaseDate != nil || item.HeroURL != nil || item.HeroBlurHash != nil {
		t.Errorf("cleared game %+v", item)
	}
}

func TestDeleteAdminGame(t *testing.T) {
	f := newFixture(t)
	const op = "deleteAdminGame"
	used := f.insertGame("Used", "used", 0)
	f.insertClip(f.adminID, &used, "failed", "private", nil)
	free := f.insertGame("Free", "free", 0)

	spectest.CheckError(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/"+used, nil), op, http.StatusConflict, "game_has_clips")
	spectest.Check(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/bad", nil), op).ExpectIssue(t, "gameId")
	spectest.Check(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/"+free, nil).Expect(t, http.StatusNoContent), op)
	spectest.CheckError(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/"+free, nil), op, http.StatusNotFound, "not_found")
}

func TestListAdminGameArtwork(t *testing.T) {
	f := newFixture(t)
	const op = "listAdminGameArtwork"
	sgdb := f.insertGame("Alpha", "alpha", 11)
	custom := f.insertGame("Custom", "custom", 0)
	url := func(id, role string) string { return "/api/v1/admin/games/" + id + "/artwork?role=" + role }

	f.sgdb.Data("/heroes/game/11", `[
		{"id":1,"url":"https://cdn.example.com/1.png","thumb":"https://cdn.example.com/1t.png","width":1920,"height":620,"style":"official"},
		{"id":2,"url":"https://cdn.example.com/2.png"}]`)
	res := spectest.Check(t, f.admin.Get(url(sgdb, "hero")).Expect(t, http.StatusOK), op)
	var body struct {
		Items []games.Asset `json:"items"`
	}
	res.JSON(t, &body)
	if len(body.Items) != 2 || body.Items[0].ID != 1 {
		t.Fatalf("artwork %s", res.Body)
	}

	spectest.CheckError(t, f.admin.Get(url(custom, "hero")), op, http.StatusBadRequest, "game_not_on_steamgriddb")
	spectest.CheckError(t, f.admin.Get(url(unknownGame, "grid")), op, http.StatusNotFound, "not_found")
	spectest.Check(t, f.admin.Get(url("not-a-uuid", "grid")), op).ExpectIssue(t, "gameId")
	for _, query := range []string{"", "?role=banner"} {
		res := spectest.CheckError(t, f.admin.Get("/api/v1/admin/games/"+sgdb+"/artwork"+query), op, http.StatusBadRequest, "validation_failed")
		if paths := res.IssuePaths(t); !slices.Equal(paths, []string{"role"}) {
			t.Errorf("issue paths %q", paths)
		}
	}

	// Upstream failures are reported, not hidden as an empty list.
	f.sgdb.Status("/logos/game/11", http.StatusInternalServerError)
	spectest.CheckError(t, f.admin.Get(url(sgdb, "logo")), op, http.StatusServiceUnavailable, "upstream_unavailable")
	f.sgdb.Status("/icons/game/11", http.StatusTeapot)
	spectest.CheckError(t, f.admin.Get(url(sgdb, "icon")), op, http.StatusBadGateway, "upstream_error")
	f.sgdb.Status("/grids/game/11", http.StatusNotFound)
	res = spectest.Check(t, f.admin.Get(url(sgdb, "grid")).Expect(t, http.StatusOK), op)
	res.JSON(t, &body)
	if len(body.Items) != 0 {
		t.Errorf("upstream 404 gave %s", res.Body)
	}
}

func TestReplaceAdminGameAsset(t *testing.T) {
	f := newFixture(t)
	const op = "replaceAdminGameAsset"
	id := f.insertGame("Alpha", "alpha", 11)
	path := func(role string) string { return "/api/v1/admin/games/" + id + "/assets/" + role }
	png := f.image(64, 48, "png")

	item := adminGame(t, f.admin.Do(http.MethodPut, path("hero"), png, "Content-Type", "image/png"), op, http.StatusOK)
	if item.Source != games.SourceCustom || item.HeroBlurHash == nil {
		t.Errorf("game after upload %+v", item)
	}
	first := keyOf(t, item.HeroURL)
	if !storage.IsGameAssetKey(first) || !f.assetExists(first) {
		t.Fatalf("stored key %q", first)
	}
	if found, _ := f.pendingDeletion(first); found {
		t.Error("the stored image kept its reservation")
	}

	// A replacement queues the image it replaces.
	jpg := f.image(40, 40, "jpg")
	item = adminGame(t, f.admin.Do(http.MethodPut, path("hero"), jpg, "Content-Type", "image/jpeg"), op, http.StatusOK)
	second := keyOf(t, item.HeroURL)
	if second == first || !f.assetExists(second) {
		t.Fatalf("second key %q", second)
	}
	if found, source := f.pendingDeletion(first); !found || source != "game-asset" {
		t.Errorf("replaced image deletion: found %v, source %q", found, source)
	}

	// Logos keep no BlurHash; WebP input works.
	webp := f.image(30, 20, "webp")
	item = adminGame(t, f.admin.Do(http.MethodPut, path("logo"), webp, "Content-Type", "image/webp"), op, http.StatusOK)
	if item.LogoURL == nil || !strings.HasPrefix(*item.LogoURL, storage.GameAssetPathPrefix) {
		t.Errorf("logo %v", item.LogoURL)
	}

	t.Run("errors", func(t *testing.T) {
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), png, "Content-Type", "text/plain"),
			op, http.StatusUnsupportedMediaType, "unsupported_media_type")
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), []byte{}, "Content-Type", "image/png"),
			op, http.StatusBadRequest, "invalid_image")
		res := spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), png, "Content-Type", "image/jpeg"),
			op, http.StatusBadRequest, "invalid_image")
		if msg := res.ErrorMessage(t); msg != "Image content type did not match bytes" {
			t.Errorf("message %q", msg)
		}
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), []byte("not an image at all"), "Content-Type", "image/png"),
			op, http.StatusBadRequest, "invalid_image")
		// A truncated image passes the header check but not the decoder.
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path("grid"), png[:len(png)/2], "Content-Type", "image/png"),
			op, http.StatusBadRequest, "invalid_image")
		spectest.CheckError(t, f.admin.Do(http.MethodPut, "/api/v1/admin/games/"+unknownGame+"/assets/hero", png, "Content-Type", "image/png"),
			op, http.StatusNotFound, "not_found")
		spectest.Check(t, f.admin.Do(http.MethodPut, "/api/v1/admin/games/not-a-uuid/assets/hero", png, "Content-Type", "image/png"), op).ExpectIssue(t, "gameId")
		res = spectest.CheckError(t, f.admin.Do(http.MethodPut, path("banner"), png, "Content-Type", "image/png"),
			op, http.StatusBadRequest, "validation_failed")
		if paths := res.IssuePaths(t); !slices.Equal(paths, []string{"role"}) {
			t.Errorf("issue paths %q", paths)
		}

		// Over the limit but within the body slack: the image check says so.
		f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
			map[string]any{"gameAssetMaxBytes": 100}).Expect(t, http.StatusOK)
		res = spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), png, "Content-Type", "image/png"),
			op, http.StatusRequestEntityTooLarge, "payload_too_large")
		if msg := res.ErrorMessage(t); !strings.HasPrefix(msg, "Image too large. Max ") {
			t.Errorf("message %q", msg)
		}
		// Beyond the slack: the body limit cuts it off.
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path("hero"), bytes.Repeat([]byte{1}, 20<<10), "Content-Type", "image/png"),
			op, http.StatusRequestEntityTooLarge, "payload_too_large")
	})

	leftovers := f.Count(`select count(*) from storage_deletion where source_type = 'storage-prewrite'`)
	if leftovers != 0 {
		t.Errorf("%d reservations left", leftovers)
	}
}

func TestDeleteAdminGameAsset(t *testing.T) {
	f := newFixture(t)
	const op = "deleteAdminGameAsset"
	id := f.insertGame("Alpha", "alpha", 11)
	item := adminGame(t, f.admin.Do(http.MethodPut, "/api/v1/admin/games/"+id+"/assets/grid",
		f.image(32, 32, "png"), "Content-Type", "image/png"), "replaceAdminGameAsset", http.StatusOK)
	key := keyOf(t, item.GridURL)

	path := "/api/v1/admin/games/" + id + "/assets/grid"
	spectest.Check(t, f.admin.Do(http.MethodDelete, path, nil).Expect(t, http.StatusNoContent), op)
	if found, _ := f.pendingDeletion(key); !found {
		t.Error("removed image not queued for deletion")
	}
	var gridURL, gridHash *string
	testutil.NoError(t, f.Pool.QueryRow(t.Context(), `select grid_url, grid_blur_hash from game where id = $1`, id).Scan(&gridURL, &gridHash))
	if gridURL != nil || gridHash != nil {
		t.Errorf("slot not cleared: %v %v", gridURL, gridHash)
	}
	// Clearing an empty slot succeeds.
	spectest.Check(t, f.admin.Do(http.MethodDelete, path, nil).Expect(t, http.StatusNoContent), op)

	spectest.CheckError(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/"+unknownGame+"/assets/grid", nil), op, http.StatusNotFound, "not_found")
	spectest.Check(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/not-a-uuid/assets/grid", nil), op).ExpectIssue(t, "gameId")
	spectest.CheckError(t, f.admin.Do(http.MethodDelete, "/api/v1/admin/games/"+id+"/assets/poster", nil), op, http.StatusBadRequest, "validation_failed")
}

func TestCreateAdminGame(t *testing.T) {
	f := newFixture(t)
	const op = "createAdminGame"
	f.insertGame("Pokemon", "pokemon", 0)
	png := f.image(80, 60, "png")
	jpg := f.image(50, 50, "jpg")

	post := func(parts ...formPart) *testutil.Response {
		body, contentType := multipartBody(t, parts...)
		return f.admin.Do(http.MethodPost, "/api/v1/admin/games", body, "Content-Type", contentType)
	}

	item := adminGame(t, post(
		formPart{name: "name", data: []byte("  Pokémon  ")},
		formPart{name: "releaseDate", data: []byte("2023-11-17T00:00:00Z")},
		formPart{name: "icon", filename: "i.jpg", contentType: "image/jpeg", data: jpg},
		formPart{name: "hero", filename: "h.png", contentType: "image/png", data: png},
		formPart{name: "ignored", data: []byte("x")},
	), op, http.StatusCreated)
	if item.Name != "Pokémon" || item.Slug != "pokemon-variant" || item.Source != games.SourceCustom ||
		item.SteamGridDBID != nil || item.ClipCount != 0 {
		t.Errorf("game %+v", item)
	}
	if item.ReleaseDate == nil || item.ReleaseDate.String() != "2023-11-17T00:00:00.000Z" {
		t.Errorf("release date %v", item.ReleaseDate)
	}
	if item.HeroBlurHash == nil || item.GridURL != nil || item.LogoURL != nil {
		t.Errorf("artwork %+v", item)
	}
	for _, url := range []*string{item.HeroURL, item.IconURL} {
		key := keyOf(t, url)
		if !strings.Contains(key, item.ID) || !f.assetExists(key) {
			t.Errorf("key %q", key)
		}
		if found, _ := f.pendingDeletion(key); found {
			t.Errorf("stored image %q kept its reservation", key)
		}
	}

	// Without images.
	item = adminGame(t, post(formPart{name: "name", data: []byte("Bare")}), op, http.StatusCreated)
	if item.Slug != "bare" || item.HeroURL != nil {
		t.Errorf("bare game %+v", item)
	}

	t.Run("errors", func(t *testing.T) {
		before := f.Count(`select count(*) from game`)

		res := spectest.CheckError(t, post(formPart{name: "releaseDate", data: []byte("yesterday")}), op, http.StatusBadRequest, "validation_failed")
		if paths := res.IssuePaths(t); !slices.Equal(paths, []string{"name", "releaseDate"}) {
			t.Errorf("issue paths %q", paths)
		}
		res = spectest.CheckError(t, post(formPart{name: "name", data: []byte("x")}, formPart{name: "logo", data: []byte("text")}),
			op, http.StatusBadRequest, "validation_failed")
		if paths := res.IssuePaths(t); !slices.Equal(paths, []string{"logo"}) {
			t.Errorf("issue paths %q", paths)
		}

		// Images are checked in role order: hero before grid.
		res = spectest.CheckError(t, post(
			formPart{name: "name", data: []byte("x")},
			formPart{name: "grid", filename: "g.png", contentType: "image/png", data: []byte("garbage")},
			formPart{name: "hero", filename: "h.png", contentType: "image/png", data: png},
		), op, http.StatusBadRequest, "invalid_image")
		if msg := res.ErrorMessage(t); msg != "grid: Unsupported or invalid image data" {
			t.Errorf("message %q", msg)
		}
		res = spectest.CheckError(t, post(
			formPart{name: "name", data: []byte("x")},
			formPart{name: "hero", filename: "h.txt", contentType: "text/plain", data: png},
		), op, http.StatusUnsupportedMediaType, "unsupported_media_type")
		if msg := res.ErrorMessage(t); msg != "hero: Unsupported image type" {
			t.Errorf("message %q", msg)
		}
		spectest.CheckError(t, f.admin.Do(http.MethodPost, "/api/v1/admin/games", map[string]any{"name": "x"}),
			op, http.StatusUnsupportedMediaType, "unsupported_media_type")

		f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
			map[string]any{"gameAssetMaxBytes": 100}).Expect(t, http.StatusOK)
		res = spectest.CheckError(t, post(
			formPart{name: "name", data: []byte("x")},
			formPart{name: "icon", filename: "i.png", contentType: "image/png", data: png},
		), op, http.StatusRequestEntityTooLarge, "payload_too_large")
		if msg := res.ErrorMessage(t); !strings.HasPrefix(msg, "icon: Image too large") {
			t.Errorf("message %q", msg)
		}
		// The whole body is capped at 4 × gameAssetMaxBytes + 16 KiB.
		spectest.CheckError(t, post(
			formPart{name: "name", data: []byte("x")},
			formPart{name: "icon", filename: "i.png", contentType: "image/png", data: bytes.Repeat([]byte{1}, 20<<10)},
		), op, http.StatusRequestEntityTooLarge, "payload_too_large")

		after := f.Count(`select count(*) from game`)
		if after != before {
			t.Errorf("failed creates left %d games", after-before)
		}
	})
}

// A game deleted while its upload was processed gets no row update, and the
// object written for it is queued for deletion now rather than when its
// reservation comes due.
func TestUploadForVanishedGame(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(t.TempDir(), "in.webp")
	testutil.NoError(t, os.WriteFile(path, f.image(16, 16, "webp"), 0o644))
	_, err := f.deps.Games.UploadAsset(t.Context(), unknownGame, games.PreparedAsset{Role: games.RoleIcon, Path: path})
	if apiErr, ok := httpx.AsError(err); !ok || apiErr.Status != http.StatusNotFound {
		t.Fatalf("err %v, want a 404", err)
	}
	var key, sourceType string
	var due bool
	testutil.NoError(t, f.Pool.QueryRow(t.Context(),
		`select storage_key, source_type, next_attempt_at <= now() from storage_deletion where namespace = 'assets'`).
		Scan(&key, &sourceType, &due))
	if !strings.Contains(key, unknownGame) || sourceType != storage.SourcePrewrite || !due || !f.assetExists(key) {
		t.Errorf("key %q, source %q, due %v", key, sourceType, due)
	}
}
