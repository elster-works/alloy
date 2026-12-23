package discoveryapi

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestListFeed(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	get := func(query string) []string {
		t.Helper()
		res := spectest.Check(t, f.Client.Get("/api/v1/feed"+query).Expect(t, 200), "listFeed")
		return testutil.ItemIDs(t, res)
	}

	// Disabled authors, unlisted, private, not-ready and image clips are out.
	equalIDs(t, "recent", get(""), w.b1, w.a1, w.a2, w.aNoGame)
	equalIDs(t, "top", get("?sort=top"), w.a2, w.a1, w.b1, w.aNoGame)
	equalIDs(t, "game", get("?filter=game&gameId="+w.alpha), w.b1, w.a1)
	equalIDs(t, "gameSlug", get("?filter=game&gameSlug=alpha-strike"), w.b1, w.a1)
	equalIDs(t, "uncategorisedSlug", get("?filter=game&gameSlug=uncategorised"), w.aNoGame)
	equalIDs(t, "uncategorised", get("?filter=game&gameId="+games.UncategorisedID), w.aNoGame)
	equalIDs(t, "game+author", get("?filter=game&gameId="+strings.ToUpper(w.alpha)+"&authorId="+w.alice.ID), w.a1)
	equalIDs(t, "author ignored without game filter", get("?authorId="+w.alice.ID), w.b1, w.a1, w.a2, w.aNoGame)
	equalIDs(t, "images", get("?media=image"), w.aImage)
	equalIDs(t, "all media", get("?media=all"), w.b1, w.a1, w.a2, w.aNoGame, w.aImage)
	equalIDs(t, "exclude", get("?excludeClipId="+w.a1), w.b1, w.a2, w.aNoGame)
	equalIDs(t, "game+exclude", get("?filter=game&gameId="+w.alpha+"&excludeClipId="+w.b1), w.a1)

	// Keyset paging through the recent order.
	first := spectest.Check(t, f.Client.Get("/api/v1/feed?limit=2").Expect(t, 200), "listFeed")
	equalIDs(t, "page 1", testutil.ItemIDs(t, first), w.b1, w.a1)
	cursor := nextCursor(t, first)
	second := spectest.Check(t, f.Client.Get("/api/v1/feed?limit=2&cursor="+cursor).Expect(t, 200), "listFeed")
	equalIDs(t, "page 2", testutil.ItemIDs(t, second), w.a2, w.aNoGame)
	if next := nextCursor(t, second); next != "" {
		t.Fatalf("last page nextCursor = %q", next)
	}
	// A recent cursor is rejected by the top order.
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?sort=top&cursor="+cursor), "listFeed", 400, "invalid_cursor")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?cursor=nope"), "listFeed", 400, "invalid_cursor")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?filter=game"), "listFeed", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?gameId=nope"), "listFeed", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?excludeClipId=nope"), "listFeed", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?limit=51"), "listFeed", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed?sort=recommended"), "listFeed", 400, "validation_failed")
}

func TestListFeedChips(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)

	res := spectest.Check(t, f.Client.Get("/api/v1/feed/chips").Expect(t, 200), "listFeedChips")
	var body struct {
		Items []struct {
			ID          string `json:"id"`
			Interaction int    `json:"interaction"`
			ClipCount   int    `json:"clipCount"`
		} `json:"items"`
	}
	res.JSON(t, &body)
	if len(body.Items) != 2 || body.Items[0].ID != w.alpha || body.Items[0].ClipCount != 2 ||
		body.Items[1].ID != w.beta || body.Items[1].ClipCount != 1 || body.Items[0].Interaction != 0 {
		t.Fatalf("anonymous chips = %+v", body.Items)
	}

	testutil.Exec(t, f.Pool,
		`insert into clip_view (clip_id, viewer_key, user_id) values ($1, 'a', $2), ($1, 'b', $2)`, w.a2, w.carol.ID)
	res = spectest.Check(t, f.SignedIn(w.carol.ID).Get("/api/v1/feed/chips?limit=1").Expect(t, 200), "listFeedChips")
	res.JSON(t, &body)
	if len(body.Items) != 1 || body.Items[0].ID != w.beta || body.Items[0].Interaction != 1 {
		t.Fatalf("carol's chips = %+v", body.Items)
	}

	res = spectest.Check(t, f.Client.Get("/api/v1/feed/chips?media=image").Expect(t, 200), "listFeedChips")
	equalIDs(t, "image chips", testutil.ItemIDs(t, res), w.alpha)
	spectest.CheckError(t, f.Client.Get("/api/v1/feed/chips?limit=41"), "listFeedChips", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/feed/chips?media=gif"), "listFeedChips", 400, "validation_failed")
}

func TestSearch(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	type result struct {
		Clips []struct {
			ID string `json:"id"`
		} `json:"clips"`
		Games []struct {
			ID        string `json:"id"`
			ClipCount int    `json:"clipCount"`
		} `json:"games"`
		Users []struct {
			Username  string `json:"username"`
			ClipCount int    `json:"clipCount"`
		} `json:"users"`
	}
	search := func(q string) result {
		t.Helper()
		res := spectest.Check(t, f.Client.Get("/api/v1/search?q="+url.QueryEscape(q)).Expect(t, 200), "search")
		out := testutil.ReadJSON[result](t, res)
		return out
	}

	// Title matches rank before description matches; dave is disabled.
	out := search("  ace ")
	if len(out.Clips) != 2 || out.Clips[0].ID != w.a1 || out.Clips[1].ID != w.aNoGame {
		t.Fatalf("ace clips = %+v", out.Clips)
	}

	// SteamGridDB hits with visible clips come first in its ranked order,
	// then local matches, de-duplicated.
	f.sgdb.Data("/search/autocomplete/alpha",
		`[{"id": 102, "name": "Beta Quest"}, {"id": 999, "name": "Unknown"}, {"id": 101, "name": "Alpha Strike"}]`)
	out = search("alpha")
	if len(out.Games) != 2 || out.Games[0].ID != w.alpha || out.Games[0].ClipCount != 2 || out.Games[1].ID != w.beta {
		t.Fatalf("alpha games = %+v", out.Games)
	}
	if len(out.Clips) != 2 || out.Clips[0].ID != w.b1 || out.Clips[1].ID != w.a1 {
		t.Fatalf("alpha clips = %+v", out.Clips)
	}

	// A SteamGridDB failure leaves the local matches.
	f.sgdb.Status("/search/autocomplete/beta", 500)
	out = search("beta")
	if len(out.Games) != 1 || out.Games[0].ID != w.beta {
		t.Fatalf("beta games = %+v", out.Games)
	}

	// Users: enabled only, most public clips first, blocks not applied.
	out = search("o")
	var names []string
	for _, u := range out.Users {
		names = append(names, u.Username)
	}
	if strings.Join(names, ",") != "bob,carol,root" || out.Users[0].ClipCount != 1 {
		t.Fatalf("users = %+v", out.Users)
	}
	out = search("ALI")
	if len(out.Users) != 1 || out.Users[0].ClipCount != 4 {
		t.Fatalf("alice = %+v", out.Users)
	}

	// The stored game-name snapshot matches clips without a game.
	out = search("mystery")
	if len(out.Clips) != 1 || out.Clips[0].ID != w.aNoGame || len(out.Games) != 0 {
		t.Fatalf("mystery = %+v", out)
	}
	if out := search("%"); len(out.Clips) != 0 || len(out.Users) != 0 {
		t.Fatalf("%% matched literally? %+v", out)
	}

	spectest.CheckError(t, f.Client.Get("/api/v1/search"), "search", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/search?q=%20%20"), "search", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/search?q="+strings.Repeat("x", 121)), "search", 400, "validation_failed")
	// The limit counts code points.
	spectest.Check(t, f.Client.Get("/api/v1/search?q="+url.QueryEscape(strings.Repeat("😀", 120))).Expect(t, 200), "search")
	spectest.CheckError(t, f.Client.Get("/api/v1/search?q=a&limit=21"), "search", 400, "validation_failed")
}

func TestListTagSuggestions(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	seed(t, f.Pool)
	suggest := func(q string) []string {
		t.Helper()
		res := spectest.Check(t, f.Client.Get("/api/v1/tags?q="+url.QueryEscape(q)).Expect(t, 200), "listTagSuggestions")
		var body struct {
			Items []string `json:"items"`
		}
		res.JSON(t, &body)
		return body.Items
	}
	if got := suggest("#A"); len(got) != 1 || got[0] != "ace" {
		t.Fatalf("#A = %v", got)
	}
	if got := suggest("c"); len(got) != 1 || got[0] != "clutch" {
		t.Fatalf("c = %v", got)
	}
	if got := suggest("###"); len(got) != 0 {
		t.Fatalf("### = %v", got)
	}
	if got := suggest("a_"); len(got) != 0 {
		t.Fatalf("a_ matched as a wildcard: %v", got)
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/tags"), "listTagSuggestions", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/tags?q="+strings.Repeat("a", 65)), "listTagSuggestions", 400, "validation_failed")
	suggest(strings.Repeat("😀", 64))
}

func TestListTagClips(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	get := func(path string) []string {
		t.Helper()
		return testutil.ItemIDs(t, spectest.Check(t, f.Client.Get(path).Expect(t, 200), "listTagClips"))
	}
	equalIDs(t, "top", get("/api/v1/tags/ACE/clips"), w.a2, w.a1, w.aNoGame)
	equalIDs(t, "recent", get("/api/v1/tags/%23ace/clips?sort=recent"), w.a1, w.a2, w.aNoGame)
	equalIDs(t, "game", get("/api/v1/tags/ace/clips?gameId="+w.alpha), w.a1)
	equalIDs(t, "placeholder is not special", get("/api/v1/tags/ace/clips?gameId="+games.UncategorisedID))
	equalIDs(t, "unknown tag", get("/api/v1/tags/nothing/clips"))

	first := spectest.Check(t, f.Client.Get("/api/v1/tags/ace/clips?limit=2").Expect(t, 200), "listTagClips")
	equalIDs(t, "page 1", testutil.ItemIDs(t, first), w.a2, w.a1)
	equalIDs(t, "page 2", get("/api/v1/tags/ace/clips?limit=2&cursor="+nextCursor(t, first)), w.aNoGame)

	spectest.CheckError(t, f.Client.Get("/api/v1/tags/%23%23/clips"), "listTagClips", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/tags/"+strings.Repeat("a", 65)+"/clips"), "listTagClips", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/tags/ace/clips?gameId=x"), "listTagClips", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/tags/ace/clips?sort=recent&cursor="+nextCursor(t, first)), "listTagClips", 400, "invalid_cursor")
}

func TestListTagGames(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	res := spectest.Check(t, f.Client.Get("/api/v1/tags/Ace/games").Expect(t, 200), "listTagGames")
	var body struct {
		ClipCount int `json:"clipCount"`
		Items     []struct {
			ID        string `json:"id"`
			ClipCount int    `json:"clipCount"`
		} `json:"items"`
	}
	res.JSON(t, &body)
	if body.ClipCount != 3 || len(body.Items) != 2 || body.Items[0].ID != w.alpha || body.Items[1].ID != w.beta ||
		body.Items[0].ClipCount != 1 {
		t.Fatalf("ace games = %+v", body)
	}
	res = spectest.Check(t, f.Client.Get("/api/v1/tags/nothing/games").Expect(t, 200), "listTagGames")
	res.JSON(t, &body)
	if body.ClipCount != 0 || len(body.Items) != 0 {
		t.Fatalf("unknown tag games = %+v", body)
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/tags/%23%23/games"), "listTagGames", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/tags/"+strings.Repeat("a", 65)+"/games"), "listTagGames", 400, "validation_failed")
}

func TestListGames(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	first := spectest.Check(t, f.Client.Get("/api/v1/games?limit=2").Expect(t, 200), "listGames")
	equalIDs(t, "page 1", testutil.ItemIDs(t, first), games.UncategorisedID, w.alpha)
	second := spectest.Check(t, f.Client.Get("/api/v1/games?limit=2&cursor="+nextCursor(t, first)).Expect(t, 200), "listGames")
	equalIDs(t, "page 2", testutil.ItemIDs(t, second), w.beta)
	if next := nextCursor(t, second); next != "" {
		t.Fatalf("last page nextCursor = %q", next)
	}
	images := spectest.Check(t, f.Client.Get("/api/v1/games?media=image").Expect(t, 200), "listGames")
	equalIDs(t, "images", testutil.ItemIDs(t, images), w.alpha)
	spectest.CheckError(t, f.Client.Get("/api/v1/games?cursor=x"), "listGames", 400, "invalid_cursor")
	spectest.CheckError(t, f.Client.Get("/api/v1/games?limit=101"), "listGames", 400, "validation_failed")
}

func TestSearchGameCatalog(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)

	f.sgdb.Data("/search/autocomplete/strike",
		`[{"id": 500, "name": "Strike Force", "types": ["game"]}, {"id": 101, "name": "Alpha Strike"}]`)
	res := spectest.Check(t, carol.Get("/api/v1/games/catalog/search?q=strike").Expect(t, 200), "searchGameCatalog")
	var body struct {
		Items []struct {
			ID      int     `json:"id"`
			IconURL *string `json:"iconUrl"`
		} `json:"items"`
	}
	res.JSON(t, &body)
	if len(body.Items) != 2 || body.Items[0].ID != 500 || body.Items[0].IconURL != nil ||
		body.Items[1].ID != 101 || body.Items[1].IconURL == nil {
		t.Fatalf("catalog search = %+v", body.Items)
	}

	f.sgdb.Status("/search/autocomplete/boom", 500)
	spectest.CheckError(t, carol.Get("/api/v1/games/catalog/search?q=boom"), "searchGameCatalog", 503, "upstream_unavailable")
	f.sgdb.Status("/search/autocomplete/odd", 400)
	spectest.CheckError(t, carol.Get("/api/v1/games/catalog/search?q=odd"), "searchGameCatalog", 502, "upstream_error")
	spectest.CheckError(t, carol.Get("/api/v1/games/catalog/search?q=%20"), "searchGameCatalog", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/catalog/search?q=strike"), "searchGameCatalog", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Get("/api/v1/games/catalog/search?q=strike"), "searchGameCatalog", 403, "forbidden")

	// 120 per minute per viewer; carol has used a few already.
	var limited *testutil.Response
	for range 121 {
		res := carol.Get("/api/v1/games/catalog/search?q=strike")
		if res.StatusCode == 429 {
			limited = res
			break
		}
		res.Expect(t, 200)
	}
	if limited == nil {
		t.Fatal("no 429 after 120 catalogue searches in a minute")
	}
	spectest.CheckError(t, limited, "searchGameCatalog", 429, "rate_limited")
	if limited.Header.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
	// Another viewer has their own bucket.
	f.SignedIn(w.admin.ID).Get("/api/v1/games/catalog/search?q=strike").Expect(t, 200)
}

func TestSearchGames(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	res := spectest.Check(t, f.SignedIn(w.carol.ID).Get("/api/v1/games/search?q=A").Expect(t, 200), "searchGames")
	equalIDs(t, "local search", testutil.ItemIDs(t, res), w.alpha, w.beta, w.gamma)
	spectest.CheckError(t, f.SignedIn(w.carol.ID).Get("/api/v1/games/search"), "searchGames", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/search?q=a"), "searchGames", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Get("/api/v1/games/search?q=a"), "searchGames", 403, "forbidden")
}

func TestResolveGame(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)
	type game struct{ ID, Name string }
	resolve := func(body any) game {
		t.Helper()
		res := spectest.Check(t, carol.Do("POST", "/api/v1/games/resolve", body).Expect(t, 200), "resolveGame")
		return testutil.ReadJSON[game](t, res)
	}

	if got := resolve(spectest.Request(t, "resolveGame", map[string]any{"steamgriddbId": 101})); got.ID != w.alpha {
		t.Fatalf("existing row = %+v", got)
	}
	f.sgdb.Data("/games/id/777", `{"id": 777, "name": "Seventh Game"}`)
	created := resolve(map[string]any{"steamgriddbId": 777})
	if created.Name != "Seventh Game" || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}
	if again := resolve(map[string]any{"steamgriddbId": 777}); again.ID != created.ID {
		t.Fatalf("second resolve = %+v, want %s", again, created.ID)
	}

	spectest.CheckError(t, carol.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 555}), "resolveGame", 404, "not_found")
	f.sgdb.Status("/games/id/666", 500)
	spectest.CheckError(t, carol.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 666}), "resolveGame", 503, "upstream_unavailable")
	for _, body := range []string{`{}`, `{"steamgriddbId": 0}`, `{"steamgriddbId": 1.5}`, `{"steamgriddbId": "5"}`, `[]`} {
		spectest.CheckError(t, carol.Do("POST", "/api/v1/games/resolve", []byte(body), "Content-Type", "application/json"),
			"resolveGame", 400, "validation_failed")
	}
	spectest.CheckError(t, f.Client.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 101}), "resolveGame", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 101}), "resolveGame", 403, "forbidden")

	// 30 per minute per viewer, one bucket with lookupGames.
	root := f.SignedIn(w.admin.ID)
	for i := range 29 {
		if res := root.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 101}); res.StatusCode != 200 {
			t.Fatalf("request %d: status %d", i+1, res.StatusCode)
		}
	}
	spectest.Check(t, root.Do("POST", "/api/v1/games/lookup", map[string]any{"names": []string{}}).Expect(t, 200), "lookupGames")
	limited := root.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 101})
	spectest.CheckError(t, limited, "resolveGame", 429, "rate_limited")
	if limited.Header.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
	spectest.CheckError(t, root.Do("POST", "/api/v1/games/lookup", map[string]any{"names": []string{"x"}}), "lookupGames", 429, "rate_limited")
	// Another viewer has their own bucket.
	resolve(map[string]any{"steamgriddbId": 101})
}

func TestLookupGames(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	carol := f.SignedIn(w.carol.ID)
	body := spectest.Request(t, "lookupGames", map[string]any{"names": []string{"Alpha Strike", "  alpha strike ", "Nothing Here"}})
	res := spectest.Check(t, carol.Do("POST", "/api/v1/games/lookup", body).Expect(t, 200), "lookupGames")
	var out struct {
		Items []struct {
			Name string `json:"name"`
			Game *struct {
				ID string `json:"id"`
			} `json:"game"`
			Reason string `json:"reason"`
		} `json:"items"`
	}
	res.JSON(t, &out)
	if len(out.Items) != 2 || out.Items[0].Game == nil || out.Items[0].Game.ID != w.alpha ||
		out.Items[0].Reason != games.ReasonIndexedExact || out.Items[1].Name != "Nothing Here" ||
		out.Items[1].Game != nil || out.Items[1].Reason != games.ReasonNoMatch {
		t.Fatalf("lookup = %+v", out.Items)
	}

	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = "game"
	}
	for _, bad := range []any{map[string]any{}, map[string]any{"names": tooMany}, map[string]any{"names": []string{"  "}},
		map[string]any{"names": []any{1}}, map[string]any{"names": []string{strings.Repeat("x", 121)}}} {
		spectest.CheckError(t, carol.Do("POST", "/api/v1/games/lookup", bad), "lookupGames", 400, "validation_failed")
	}
	spectest.CheckError(t, f.Client.Do("POST", "/api/v1/games/lookup", body), "lookupGames", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Do("POST", "/api/v1/games/lookup", body), "lookupGames", 403, "forbidden")
}

func TestGetGame(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	count := func(path string) (string, int) {
		t.Helper()
		res := spectest.Check(t, f.Client.Get(path).Expect(t, 200), "getGame")
		var body struct {
			ID        string `json:"id"`
			ClipCount int    `json:"clipCount"`
		}
		res.JSON(t, &body)
		return body.ID, body.ClipCount
	}
	if id, n := count("/api/v1/games/alpha-strike"); id != w.alpha || n != 2 {
		t.Fatalf("alpha = %s %d", id, n)
	}
	if id, n := count("/api/v1/games/alpha-strike?media=image"); id != w.alpha || n != 1 {
		t.Fatalf("alpha images = %s %d", id, n)
	}
	if id, n := count("/api/v1/games/gamma"); id != w.gamma || n != 0 {
		t.Fatalf("gamma = %s %d", id, n)
	}
	for _, path := range []string{"/api/v1/games/uncategorised", "/api/v1/games/" + games.UncategorisedID} {
		if id, n := count(path); id != games.UncategorisedID || n != 1 {
			t.Fatalf("%s = %s %d", path, id, n)
		}
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/games/nope"), "getGame", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/Bad_Slug"), "getGame", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/alpha-strike?media=gif"), "getGame", 400, "validation_failed")
}

func TestListGameCreators(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	res := spectest.Check(t, f.Client.Get("/api/v1/games/alpha-strike/creators").Expect(t, 200), "listGameCreators")
	equalIDs(t, "alpha creators", testutil.ItemIDs(t, res), w.alice.ID, w.bob.ID)
	res = spectest.Check(t, f.Client.Get("/api/v1/games/uncategorised/creators").Expect(t, 200), "listGameCreators")
	equalIDs(t, "uncategorised creators", testutil.ItemIDs(t, res), w.alice.ID)
	spectest.CheckError(t, f.Client.Get("/api/v1/games/nope/creators"), "listGameCreators", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/NOPE/creators"), "listGameCreators", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/games/alpha-strike/creators?limit=25"), "listGameCreators", 400, "validation_failed")
}

func TestListUsers(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	res := spectest.Check(t, f.Client.Get("/api/v1/users?q=O").Expect(t, 200), "listUsers")
	equalIDs(t, "anonymous", testutil.ItemIDs(t, res), w.bob.ID, w.carol.ID, w.admin.ID)

	// Carol blocked bob: bob sees neither himself nor carol, and vice versa.
	testutil.Exec(t, f.Pool,
		`insert into block (blocker_id, blocked_id) values ($1, $2)`, w.carol.ID, w.bob.ID)
	res = spectest.Check(t, f.SignedIn(w.bob.ID).Get("/api/v1/users?q=o").Expect(t, 200), "listUsers")
	equalIDs(t, "bob", testutil.ItemIDs(t, res), w.admin.ID)
	res = spectest.Check(t, f.SignedIn(w.carol.ID).Get("/api/v1/users?q=o&limit=1").Expect(t, 200), "listUsers")
	equalIDs(t, "carol", testutil.ItemIDs(t, res), w.admin.ID)
	res = spectest.Check(t, f.Client.Get("/api/v1/users?q=_").Expect(t, 200), "listUsers")
	equalIDs(t, "underscore is literal", testutil.ItemIDs(t, res))

	spectest.CheckError(t, f.Client.Get("/api/v1/users?q=%20"), "listUsers", 400, "validation_failed")
	spectest.CheckError(t, f.Client.Get("/api/v1/users?q="+strings.Repeat("a", 65)), "listUsers", 400, "validation_failed")
}

type countsBody struct {
	Clips       int `json:"clips"`
	Screenshots int `json:"screenshots"`
	Games       int `json:"games"`
}

func TestGetUserProfile(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	res := spectest.Check(t, f.Client.Get("/api/v1/users/ALICE").Expect(t, 200), "getUserProfile")
	var body struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Counts countsBody `json:"counts"`
	}
	res.JSON(t, &body)
	if body.User.ID != w.alice.ID || body.Counts != (countsBody{Clips: 3, Screenshots: 1, Games: 2}) {
		t.Fatalf("profile = %+v", body)
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/users/dave"), "getUserProfile", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/users/nobody"), "getUserProfile", 404, "not_found")
}

func TestGetUserRelationship(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	type viewer struct {
		IsSelf      bool `json:"isSelf"`
		IsBlocked   bool `json:"isBlocked"`
		IsBlockedBy bool `json:"isBlockedBy"`
	}
	type body struct {
		Viewer *viewer     `json:"viewer"`
		Counts *countsBody `json:"counts"`
	}
	read := func(res *testutil.Response) body {
		t.Helper()
		spectest.Check(t, res.Expect(t, 200), "getUserRelationship")
		out := testutil.ReadJSON[body](t, res)
		return out
	}
	if got := read(f.Client.Get("/api/v1/users/alice/relationship")); got.Viewer != nil || got.Counts != nil {
		t.Fatalf("anonymous = %+v", got)
	}
	if got := read(f.SignedIn(w.bob.ID).Get("/api/v1/users/alice/relationship")); got.Viewer == nil ||
		*got.Viewer != (viewer{}) || got.Counts != nil {
		t.Fatalf("bob = %+v", got)
	}
	restricted := countsBody{Clips: 4, Screenshots: 1, Games: 2}
	if got := read(f.SignedIn(w.alice.ID).Get("/api/v1/users/Alice/relationship")); got.Viewer == nil ||
		*got.Viewer != (viewer{IsSelf: true}) || got.Counts == nil || *got.Counts != restricted {
		t.Fatalf("alice = %+v", got)
	}
	if got := read(f.SignedIn(w.admin.ID).Get("/api/v1/users/alice/relationship")); got.Viewer == nil ||
		got.Viewer.IsSelf || got.Counts == nil || *got.Counts != restricted {
		t.Fatalf("admin = %+v", got)
	}
	// A disabled session is treated as signed out.
	if got := read(f.SignedIn(w.dave.ID).Get("/api/v1/users/alice/relationship")); got.Viewer != nil {
		t.Fatalf("dave = %+v", got)
	}

	bob := f.SignedIn(w.bob.ID)
	spectest.Check(t, bob.Do("PUT", "/api/v1/users/alice/block", nil).Expect(t, 204), "blockUser")
	if got := read(bob.Get("/api/v1/users/alice/relationship")); *got.Viewer != (viewer{IsBlocked: true}) {
		t.Fatalf("bob after block = %+v", got)
	}
	if got := read(f.SignedIn(w.alice.ID).Get("/api/v1/users/bob/relationship")); *got.Viewer != (viewer{IsBlockedBy: true}) {
		t.Fatalf("alice after block = %+v", got)
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/users/dave/relationship"), "getUserRelationship", 404, "not_found")
	spectest.CheckError(t, bob.Get("/api/v1/users/nobody/relationship"), "getUserRelationship", 404, "not_found")
}

func TestListUserClips(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	get := func(client *testutil.Client, path string) []string {
		t.Helper()
		return testutil.ItemIDs(t, spectest.Check(t, client.Get(path).Expect(t, 200), "listUserClips"))
	}
	anon := f.Client
	alice := f.SignedIn(w.alice.ID)
	admin := f.SignedIn(w.admin.ID)

	public := []string{w.a1, w.a2, w.aNoGame, w.aImage}
	equalIDs(t, "anonymous", get(anon, "/api/v1/users/alice/clips"), public...)
	equalIDs(t, "bob", get(f.SignedIn(w.bob.ID), "/api/v1/users/alice/clips"), public...)
	everything := []string{w.a1, w.aPrivate, w.a2, w.aNoGame, w.aImage, w.aPending}
	equalIDs(t, "owner", get(alice, "/api/v1/users/ALICE/clips"), everything...)
	equalIDs(t, "admin", get(admin, "/api/v1/users/alice/clips"), everything...)

	// A token without clips:read is no reader, even of its owner's clips.
	rawToken := auth.RandomToken(32)
	testutil.Exec(t, f.Pool, `insert into auth_session (token_hash, user_id, expires_at, client_kind, permissions, device_name)
		values ($1, $2, now() + interval '1 day', 'device', ARRAY['profile:write'], 'Script')`,
		auth.HashToken(rawToken), w.alice.ID)
	scoped := *f.Client
	scoped.Header = http.Header{"Authorization": {"Bearer " + rawToken}}
	equalIDs(t, "owner's token without clips:read", get(&scoped, "/api/v1/users/alice/clips"), public...)

	equalIDs(t, "tagged", get(anon, "/api/v1/users/alice/clips?tab=tagged"), w.b1)
	equalIDs(t, "tagged, owner", get(alice, "/api/v1/users/alice/clips?tab=tagged"), w.b1)
	equalIDs(t, "tagged, admin", get(admin, "/api/v1/users/alice/clips?tab=tagged"), w.bUnlisted, w.b1)

	equalIDs(t, "game", get(anon, "/api/v1/users/alice/clips?game=alpha-strike"), w.a1, w.aImage)
	equalIDs(t, "videos", get(anon, "/api/v1/users/alice/clips?media=video"), w.a1, w.a2, w.aNoGame)
	equalIDs(t, "views", get(anon, "/api/v1/users/alice/clips?sort=views"), w.a2, w.a1, w.aNoGame, w.aImage)
	equalIDs(t, "oldest", get(anon, "/api/v1/users/alice/clips?sort=oldest"), w.aImage, w.aNoGame, w.a2, w.a1)

	first := spectest.Check(t, anon.Get("/api/v1/users/alice/clips?limit=3").Expect(t, 200), "listUserClips")
	equalIDs(t, "page 1", testutil.ItemIDs(t, first), w.a1, w.a2, w.aNoGame)
	second := spectest.Check(t, anon.Get("/api/v1/users/alice/clips?limit=3&cursor="+nextCursor(t, first)).Expect(t, 200), "listUserClips")
	equalIDs(t, "page 2", testutil.ItemIDs(t, second), w.aImage)
	if next := nextCursor(t, second); next != "" {
		t.Fatalf("last page nextCursor = %q", next)
	}

	equalIDs(t, "no clips", get(anon, "/api/v1/users/carol/clips"))
	spectest.CheckError(t, anon.Get("/api/v1/users/nobody/clips"), "listUserClips", 404, "not_found")
	spectest.CheckError(t, anon.Get("/api/v1/users/dave/clips"), "listUserClips", 404, "not_found")
	spectest.CheckError(t, anon.Get("/api/v1/users/alice/clips?cursor=x"), "listUserClips", 400, "invalid_cursor")
	spectest.CheckError(t, anon.Get("/api/v1/users/alice/clips?tab=liked"), "listUserClips", 400, "validation_failed")
	spectest.CheckError(t, anon.Get("/api/v1/users/alice/clips?game="+strings.Repeat("g", 201)), "listUserClips", 400, "validation_failed")
}

func TestListUserGames(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	type item struct {
		ID        string `json:"id"`
		ClipCount int    `json:"clipCount"`
	}
	read := func(res *testutil.Response) []item {
		t.Helper()
		spectest.Check(t, res.Expect(t, 200), "listUserGames")
		return testutil.ReadItems[item](t, res)
	}
	if got := read(f.Client.Get("/api/v1/users/alice/games")); len(got) != 2 ||
		got[0] != (item{w.alpha, 2}) || got[1] != (item{w.beta, 1}) {
		t.Fatalf("anonymous = %+v", got)
	}
	if got := read(f.SignedIn(w.alice.ID).Get("/api/v1/users/alice/games")); len(got) != 2 || got[0] != (item{w.alpha, 3}) {
		t.Fatalf("owner = %+v", got)
	}
	first := f.Client.Get("/api/v1/users/alice/games?limit=1")
	if got := read(first); len(got) != 1 || got[0].ID != w.alpha {
		t.Fatalf("page 1 = %+v", got)
	}
	if got := read(f.Client.Get("/api/v1/users/alice/games?limit=1&cursor=" + nextCursor(t, first))); len(got) != 1 || got[0].ID != w.beta {
		t.Fatalf("page 2 = %+v", got)
	}
	spectest.CheckError(t, f.Client.Get("/api/v1/users/nobody/games"), "listUserGames", 404, "not_found")
	spectest.CheckError(t, f.Client.Get("/api/v1/users/alice/games?cursor=x"), "listUserGames", 400, "invalid_cursor")
	spectest.CheckError(t, f.Client.Get("/api/v1/users/alice/games?limit=49"), "listUserGames", 400, "validation_failed")
}

func blockCount(t *testing.T, f *fixture) int {
	t.Helper()
	return testutil.Value[int](t, f.Pool, `select count(*) from block`)
}

func TestBlockUser(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	bob := f.SignedIn(w.bob.ID)
	spectest.Check(t, bob.Do("PUT", "/api/v1/users/Alice/block", nil).Expect(t, 204), "blockUser")
	spectest.Check(t, bob.Do("PUT", "/api/v1/users/alice/block", nil).Expect(t, 204), "blockUser")
	if n := blockCount(t, f); n != 1 {
		t.Fatalf("blocks = %d, want 1", n)
	}
	spectest.CheckError(t, bob.Do("PUT", "/api/v1/users/BOB/block", nil), "blockUser", 400, "cannot_block_self")
	spectest.CheckError(t, bob.Do("PUT", "/api/v1/users/nobody/block", nil), "blockUser", 404, "not_found")
	spectest.CheckError(t, bob.Do("PUT", "/api/v1/users/dave/block", nil), "blockUser", 404, "not_found")
	spectest.CheckError(t, f.Client.Do("PUT", "/api/v1/users/alice/block", nil), "blockUser", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Do("PUT", "/api/v1/users/alice/block", nil), "blockUser", 403, "forbidden")
	if n := blockCount(t, f); n != 1 {
		t.Fatalf("blocks = %d, want 1", n)
	}
}

func TestUnblockUser(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	w := seed(t, f.Pool)
	bob := f.SignedIn(w.bob.ID)
	spectest.Check(t, bob.Do("PUT", "/api/v1/users/alice/block", nil).Expect(t, 204), "blockUser")
	spectest.Check(t, f.SignedIn(w.alice.ID).Do("PUT", "/api/v1/users/bob/block", nil).Expect(t, 204), "blockUser")
	spectest.Check(t, bob.Do("DELETE", "/api/v1/users/ALICE/block", nil).Expect(t, 204), "unblockUser")
	// Only bob's own block goes.
	if n := blockCount(t, f); n != 1 {
		t.Fatalf("blocks = %d, want 1", n)
	}
	spectest.Check(t, bob.Do("DELETE", "/api/v1/users/alice/block", nil).Expect(t, 204), "unblockUser")
	spectest.Check(t, bob.Do("DELETE", "/api/v1/users/bob/block", nil).Expect(t, 204), "unblockUser")
	spectest.CheckError(t, bob.Do("DELETE", "/api/v1/users/nobody/block", nil), "unblockUser", 404, "not_found")
	spectest.CheckError(t, f.Client.Do("DELETE", "/api/v1/users/alice/block", nil), "unblockUser", 401, "unauthorized")
	spectest.CheckError(t, f.SignedIn(w.dave.ID).Do("DELETE", "/api/v1/users/alice/block", nil), "unblockUser", 403, "forbidden")
}

// With "require sign-in to browse" on, every discovery operation needs an
// active session, and the gate answers before any route's own session
// requirement.
func TestBrowseGate(t *testing.T) {
	t.Parallel()
	f := setup(t, true)
	w := seed(t, f.Pool)
	dave := f.SignedIn(w.dave.ID)
	carol := f.SignedIn(w.carol.ID)
	gets := map[string]string{
		"listFeed":            "/api/v1/feed",
		"listFeedChips":       "/api/v1/feed/chips",
		"search":              "/api/v1/search?q=a",
		"listTagSuggestions":  "/api/v1/tags?q=a",
		"listTagClips":        "/api/v1/tags/ace/clips",
		"listTagGames":        "/api/v1/tags/ace/games",
		"listGames":           "/api/v1/games",
		"getGame":             "/api/v1/games/alpha-strike",
		"listGameCreators":    "/api/v1/games/alpha-strike/creators",
		"listUsers":           "/api/v1/users?q=a",
		"getUserProfile":      "/api/v1/users/alice",
		"getUserRelationship": "/api/v1/users/alice/relationship",
		"listUserClips":       "/api/v1/users/alice/clips",
		"listUserGames":       "/api/v1/users/alice/games",
	}
	for op, path := range gets {
		spectest.CheckError(t, f.Client.Get(path), op, 401, "unauthorized")
		spectest.CheckError(t, dave.Get(path), op, 401, "unauthorized")
		spectest.Check(t, carol.Get(path).Expect(t, 200), op)
	}
	// Authenticated routes enforce their own permission check (403 for disabled accounts).
	spectest.CheckError(t, dave.Get("/api/v1/games/search?q=a"), "searchGames", 403, "forbidden")
	spectest.CheckError(t, dave.Do("PUT", "/api/v1/users/alice/block", nil), "blockUser", 403, "forbidden")
	spectest.CheckError(t, dave.Do("POST", "/api/v1/games/resolve", map[string]any{"steamgriddbId": 101}), "resolveGame", 403, "forbidden")
}
