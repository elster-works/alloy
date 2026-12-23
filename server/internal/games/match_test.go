package games

import (
	"context"
	"net/http"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestMatchNames(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	viewer := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "viewer"})
	other := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "other"})

	hollow := insertGame(t, env.pool, "Hollow Knight", "hollow-knight", new(int32(1)))
	doom := insertGame(t, env.pool, "DOOM Eternal®", "doom-eternal", new(int32(3)))
	// An exact name beats a normalized one, whatever their clip counts.
	clips(t, env.pool, 3, clipSpec{author: other.ID, game: insertGame(t, env.pool, "Half-Life", "half-life", nil)})
	halfLife := insertGame(t, env.pool, "Half_Life", "half-life-variant", nil)
	// Two games named "Portal": the viewer's own clip decides, and without a
	// viewer the more clipped one.
	portalA := insertGame(t, env.pool, "Portal", "portal", new(int32(10)))
	portalB := insertGame(t, env.pool, "Portal", "portal-variant", new(int32(11)))
	clips(t, env.pool, 5, clipSpec{author: other.ID, game: portalA})
	insertClip(t, env.pool, clipSpec{author: viewer.ID, game: portalB})
	// Known to the catalogue under another name: found through SteamGridDB,
	// with the row's own artwork.
	testutil.Exec(t, env.pool, `insert into game (steamgriddb_id, source, name, name_key, slug, icon_url)
		values (40, 'steamgriddb', 'CS2 (2023)', 'cs2 2023', 'cs2', 'https://cdn.example/cs2.png')`)

	env.fake.Data("/search/autocomplete/Counter-Strike%202", `[{"id":41,"name":"Counter-Strike"},{"id":40,"name":"CS2"}]`)
	env.fake.Data("/search/autocomplete/Celeste", `[
		{"id":21,"name":"Celeste Classic"},
		{"id":20,"name":"Celeste","release_date":1516838400,"types":["game"],"verified":true}]`)
	env.fake.Data("/icons/game/20", `[{"id":1,"url":"https://cdn2.steamgriddb.com/icon/celeste.png"}]`)
	env.fake.Data("/search/autocomplete/Half%20Life%20Alyx", `[{"id":31,"name":"Half-Life 2"},{"id":30,"name":"Half-Life: Alyx"}]`)
	env.fake.Data("/icons/game/30", `[]`)
	env.fake.Data("/logos/game/30", `[{"id":2,"url":"https://cdn2.steamgriddb.com/logo/alyx.png"}]`)
	env.fake.Data("/search/autocomplete/Obscure", `[{"id":50,"name":"Something Else"},{"id":51,"name":"Another"}]`)
	env.fake.Handle("/search/autocomplete/Outage", statusHandler(http.StatusInternalServerError))
	before := gameCount(t, env.pool, `true`)

	queries := []NameQuery{
		{Name: " hollow knight "},
		{Name: "Doom Eternal"},
		{Name: "half_life"},
		{Name: "Portal"},
		{Name: "HK", Aliases: []string{"Hollow Knight"}},
		{Name: "Celeste"},
		{Name: "Celeste", Aliases: []string{"Celeste Classic"}},
		{Name: "Half Life Alyx"},
		{Name: "Counter-Strike 2", Aliases: []string{"", "CS2"}},
		{Name: "Obscure"},
		{Name: "Outage"},
		{Name: "Unknown Game"},
		{Name: ""},
	}
	type want struct {
		game       string
		steamgrid  int32
		icon, logo string
	}
	wants := []want{
		{game: hollow},
		{game: doom},
		{game: halfLife},
		{game: portalB},
		{game: hollow},
		{steamgrid: 20, icon: "https://cdn2.steamgriddb.com/icon/celeste.png"},
		{steamgrid: 20, icon: "https://cdn2.steamgriddb.com/icon/celeste.png"},
		{steamgrid: 30, logo: "https://cdn2.steamgriddb.com/logo/alyx.png"},
		{steamgrid: 40, icon: "https://cdn.example/cs2.png"},
		{steamgrid: 50},
		{},
		{},
		{},
	}
	matches, err := env.svc.MatchNames(ctx, queries, viewer.ID)
	if err != nil {
		t.Fatalf("MatchNames: %v", err)
	}
	if len(matches) != len(wants) {
		t.Fatalf("matches = %d, want %d", len(matches), len(wants))
	}
	str := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	for i, w := range wants {
		got, name := matches[i], queries[i].Name
		switch {
		case w.game != "":
			if got.Game == nil || got.Game.ID != w.game || got.CatalogMatch != nil {
				t.Errorf("%d %q: match = %+v, want game %s", i, name, got, w.game)
			}
		case w.steamgrid != 0:
			if got.Game != nil || got.CatalogMatch == nil || got.CatalogMatch.ID != w.steamgrid ||
				str(got.CatalogMatch.IconURL) != w.icon || str(got.CatalogMatch.LogoURL) != w.logo {
				t.Errorf("%d %q: match = %+v (%+v), want SteamGridDB %d", i, name, got, got.CatalogMatch, w.steamgrid)
			}
		case got.Game != nil || got.CatalogMatch != nil:
			t.Errorf("%d %q: match = %+v, want none", i, name, got)
		}
	}
	if celeste := matches[5].CatalogMatch; celeste != nil &&
		(celeste.Name != "Celeste" || celeste.ReleaseDate == nil || celeste.Verified == nil || !*celeste.Verified || len(celeste.Types) != 1) {
		t.Errorf("Celeste = %+v", celeste)
	}

	// A catalogue match never asks SteamGridDB, and nothing is persisted.
	if n := env.fake.Count("/search/autocomplete/hollow%20knight") + env.fake.Count("/search/autocomplete/HK"); n != 0 {
		t.Errorf("catalogue matches searched SteamGridDB %d times", n)
	}
	if n := env.fake.Count("/games/id/20"); n != 0 {
		t.Errorf("a SteamGridDB match was ingested")
	}
	if after := gameCount(t, env.pool, `true`); after != before {
		t.Errorf("games = %d, want %d: matching created rows", after, before)
	}

	// Signed out, "Portal" goes to the more clipped game.
	matches, err = env.svc.MatchNames(ctx, []NameQuery{{Name: "Portal"}}, "")
	if err != nil || matches[0].Game == nil || matches[0].Game.ID != portalA {
		t.Fatalf("signed-out match = %+v, %v", matches, err)
	}

	if matches, err := env.svc.MatchNames(ctx, nil, viewer.ID); err != nil || len(matches) != 0 {
		t.Fatalf("no queries = %+v, %v", matches, err)
	}
}
