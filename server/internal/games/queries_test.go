package games

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func insertGame(t *testing.T, pool *pgxpool.Pool, name, slug string, steamgriddbID *int32) string {
	t.Helper()
	return testutil.Value[string](t, pool,
		`insert into game (steamgriddb_id, source, name, slug) values ($1, $2, $3, $4) returning id`,
		steamgriddbID, map[bool]string{true: SourceSteamGridDB, false: SourceCustom}[steamgriddbID != nil], name, slug,
	)
}

type clipSpec struct {
	author    string
	game      string // game id, "" for none
	snapshot  string // clip.game, defaults to nothing
	kind      string
	status    string
	privacy   string
	published time.Time
}

func insertClip(t *testing.T, pool *pgxpool.Pool, spec clipSpec) string {
	t.Helper()
	if spec.kind == "" {
		spec.kind = MediaVideo
	}
	if spec.status == "" {
		spec.status = "ready"
	}
	if spec.privacy == "" {
		spec.privacy = "public"
	}
	var published *time.Time
	if !spec.published.IsZero() {
		published = &spec.published
	}
	return testutil.Value[string](t, pool,
		`insert into clip (author_id, title, game_id, game, media_kind, status, privacy, published_at)
		 values ($1, 'clip', nullif($2, '')::uuid, nullif($3, ''), $4, $5, $6, $7) returning id`,
		spec.author, spec.game, spec.snapshot, spec.kind, spec.status, spec.privacy, published,
	)
}

func clips(t *testing.T, pool *pgxpool.Pool, n int, spec clipSpec) {
	t.Helper()
	for range n {
		insertClip(t, pool, spec)
	}
}

func TestLookupByName(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	viewer := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "viewer"})
	other := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "other"})

	hollow := insertGame(t, env.pool, "Hollow Knight", "hollow-knight", new(int32(1)))
	clips(t, env.pool, 1, clipSpec{author: other.ID, game: hollow})
	// Matched only through the name stored on one of its clips.
	snap := insertGame(t, env.pool, "Silksong (Team Cherry)", "silksong", nil)
	insertClip(t, env.pool, clipSpec{author: other.ID, game: snap, snapshot: "Hollow Knight: Silksong"})
	doom := insertGame(t, env.pool, "DOOM Eternal®", "doom-eternal", new(int32(3)))
	// Both B and C have a clip by the viewer. B wins on total clips.
	portalA := insertGame(t, env.pool, "Portal", "portal", new(int32(10)))
	portalB := insertGame(t, env.pool, "Portal", "portal-variant", new(int32(11)))
	portalC := insertGame(t, env.pool, "Portal", "portal-variant-2", nil)
	clips(t, env.pool, 5, clipSpec{author: other.ID, game: portalA})
	insertClip(t, env.pool, clipSpec{author: viewer.ID, game: portalB})
	insertClip(t, env.pool, clipSpec{author: other.ID, game: portalB})
	insertClip(t, env.pool, clipSpec{author: viewer.ID, game: portalC})
	// A more popular normalized match cannot displace an exact one.
	tetrisC := insertGame(t, env.pool, "Tetris®", "tetris-special", nil)
	clips(t, env.pool, 5, clipSpec{author: other.ID, game: tetrisC})
	tetrisA := insertGame(t, env.pool, "Tetris", "tetris", nil)
	tetrisB := insertGame(t, env.pool, "Tetris", "tetris-variant", nil)
	clips(t, env.pool, 3, clipSpec{author: other.ID, game: tetrisA})
	clips(t, env.pool, 1, clipSpec{author: other.ID, game: tetrisB})
	// Two games named "Pong" with equal standing: ambiguous.
	pongA := insertGame(t, env.pool, "Pong", "pong", new(int32(40)))
	pongB := insertGame(t, env.pool, "Pong", "pong-variant", new(int32(41)))
	env.fake.Data("/search/autocomplete/Pong", `[{"id":40,"name":"Pong"},{"id":41,"name":"Pong"}]`)
	// Personal history wins even when its total score (11) is lower.
	braidA := insertGame(t, env.pool, "Braid", "braid", nil)
	braidB := insertGame(t, env.pool, "Braid", "braid-variant", nil)
	clips(t, env.pool, 14, clipSpec{author: other.ID, game: braidA})
	viewed := insertClip(t, env.pool, clipSpec{author: other.ID, game: braidB})
	testutil.Exec(t, env.pool, `insert into clip_view (clip_id, viewer_key, user_id) values ($1, 'k', $2)`, viewed, viewer.ID)
	// SteamGridDB lists two exact hits. Both local matches are normalized
	// only, so the one with clips breaks the tie.
	insertGame(t, env.pool, "Quake™", "quake-original", new(int32(50)))
	quake := insertGame(t, env.pool, "Quake®", "quake", new(int32(51)))
	insertClip(t, env.pool, clipSpec{author: other.ID, game: quake})

	env.fake.Data("/search/autocomplete/Celeste", `[{"id":20,"name":"Celeste"},{"id":21,"name":"Celeste Classic"},{"id":20,"name":"Celeste"}]`)
	env.sgdbGame(20, "Celeste", nil)
	env.fake.Data("/search/autocomplete/Half%20Life%20Alyx", `[{"id":30,"name":"Half-Life: Alyx"}]`)
	env.sgdbGame(30, "Half-Life: Alyx", nil)
	env.fake.Data("/search/autocomplete/Quake", `[{"id":50,"name":"Quake"},{"id":51,"name":"Quake"}]`)
	env.fake.Data("/search/autocomplete/Snake", `[{"id":60,"name":"Snake"},{"id":61,"name":"SNAKE"}]`)
	env.fake.Handle("/search/autocomplete/doom%20eternal", statusHandler(http.StatusInternalServerError))
	env.fake.Handle("/search/autocomplete/Outage", statusHandler(http.StatusInternalServerError))
	// A unique SteamGridDB match whose ingest fails degrades to no-match.
	env.fake.Data("/search/autocomplete/Broken", `[{"id":70,"name":"Broken"}]`)
	env.fake.Handle("/games/id/70", statusHandler(http.StatusBadGateway))

	names := []string{
		" hollow knight ", "HOLLOW KNIGHT", "", "hollow knight: silksong", "Celeste", "Half Life Alyx",
		"doom eternal", "Portal", "Tetris", "Pong", "Braid", "Quake", "Snake", "Outage", "Broken", "Unknown Game",
	}
	results, err := env.svc.LookupByName(ctx, names, viewer.ID)
	if err != nil {
		t.Fatalf("LookupByName: %v", err)
	}
	type want struct {
		name, reason, gameID, gameName string
	}
	wants := []want{
		{"hollow knight", ReasonIndexedExact, hollow, ""},
		{"hollow knight: silksong", ReasonIndexedExact, snap, ""},
		{"Celeste", ReasonSteamGridDBExact, "", "Celeste"},
		{"Half Life Alyx", ReasonSteamGridDBNormalized, "", "Half-Life: Alyx"},
		{"doom eternal", ReasonIndexedNormalized, doom, ""},
		{"Portal", ReasonIndexedExact, portalB, ""},
		{"Tetris", ReasonIndexedExact, tetrisA, ""},
		{"Pong", ReasonAmbiguous, "", ""},
		{"Braid", ReasonIndexedExact, braidB, ""},
		{"Quake", ReasonIndexedNormalized, quake, ""},
		{"Snake", ReasonAmbiguous, "", ""},
		{"Outage", ReasonNoMatch, "", ""},
		{"Broken", ReasonNoMatch, "", ""},
		{"Unknown Game", ReasonNoMatch, "", ""},
	}
	if len(results) != len(wants) {
		t.Fatalf("results = %d, want %d: %+v", len(results), len(wants), results)
	}
	for i, w := range wants {
		got := results[i]
		if got.Name != w.name || got.Reason != w.reason {
			t.Errorf("result %d = %s/%s, want %s/%s", i, got.Name, got.Reason, w.name, w.reason)
			continue
		}
		switch {
		case w.gameID != "" && (got.Game == nil || got.Game.ID != w.gameID):
			t.Errorf("%s: game = %+v, want %s", w.name, got.Game, w.gameID)
		case w.gameName != "" && (got.Game == nil || got.Game.Name != w.gameName || got.Game.ID == ""):
			t.Errorf("%s: game = %+v, want a persisted %s", w.name, got.Game, w.gameName)
		case w.gameID == "" && w.gameName == "" && got.Game != nil:
			t.Errorf("%s: game = %+v, want none", w.name, got.Game)
		}
		wantConfidence := 0
		if got.Game != nil {
			wantConfidence = 1
		}
		if got.Confidence != wantConfidence {
			t.Errorf("%s: confidence = %d", w.name, got.Confidence)
		}
	}
	// A confident local exact match never asks SteamGridDB.
	if n := env.fake.Count("/search/autocomplete/hollow%20knight"); n != 0 {
		t.Errorf("indexed exact match searched SteamGridDB")
	}
	// The SteamGridDB matches were persisted.
	if n := gameCount(t, env.pool, `steamgriddb_id in (20, 30)`); n != 2 {
		t.Errorf("persisted SteamGridDB matches = %d", n)
	}

	// Signed out, "Portal" goes to the more clipped game, and "Braid" too.
	results, err = env.svc.LookupByName(ctx, []string{"Portal", "Braid"}, "")
	if err != nil || results[0].Game == nil || results[0].Game.ID != portalA || results[1].Game == nil || results[1].Game.ID != braidA {
		t.Fatalf("signed-out results = %+v, %v", results, err)
	}

	// Tied exact matches fall through to normalized matches. Only Tetris
	// has a unique winner there.
	clips(t, env.pool, 2, clipSpec{author: other.ID, game: tetrisB})
	insertClip(t, env.pool, clipSpec{author: other.ID, game: pongA})
	insertClip(t, env.pool, clipSpec{author: other.ID, game: pongB})
	tied, err := env.svc.LookupByName(ctx, []string{"Tetris", "Pong"}, "")
	if err != nil || len(tied) != 2 || tied[0].Reason != ReasonIndexedNormalized || tied[0].Game == nil ||
		tied[0].Game.ID != tetrisC || tied[1].Reason != ReasonAmbiguous {
		t.Fatalf("tied results = %+v, %v", tied, err)
	}

	if results, err := env.svc.LookupByName(ctx, []string{" ", ""}, ""); err != nil || len(results) != 0 || results == nil {
		t.Fatalf("blank names = %#v, %v", results, err)
	}
}

type listingFixture struct {
	alice, bob, carol, disabled  string
	twinA, twinB, solo, img, top string
}

// seedListings builds games whose counts tie on purpose:
//
//	top   "Zeta"  3 public videos (alice 2, bob 1)
//	twinA "Twin"  2 public videos (ids decide the order of the two twins)
//	twinB "Twin"  2 public videos
//	solo  "Alpha" 2 public videos (sorts before the twins by name)
//	img   "Image" 1 public screenshot
//	plus non-listed clips (private, unlisted, processing, disabled author)
//	and 2 public uncategorised videos.
func seedListings(t *testing.T, pool *pgxpool.Pool) listingFixture {
	var f listingFixture
	f.alice = testutil.CreateUser(t, pool, testutil.UserOptions{Username: "alice"}).ID
	f.bob = testutil.CreateUser(t, pool, testutil.UserOptions{Username: "bob"}).ID
	f.carol = testutil.CreateUser(t, pool, testutil.UserOptions{Username: "carol"}).ID
	f.disabled = testutil.CreateUser(t, pool, testutil.UserOptions{Username: "dave", Status: "disabled"}).ID

	f.top = insertGame(t, pool, "Zeta", "zeta", nil)
	f.twinA = insertGame(t, pool, "Twin", "twin", nil)
	f.twinB = insertGame(t, pool, "Twin", "twin-variant", nil)
	if f.twinB < f.twinA {
		f.twinA, f.twinB = f.twinB, f.twinA
	}
	f.solo = insertGame(t, pool, "Alpha", "alpha", new(int32(5)))
	f.img = insertGame(t, pool, "Image", "image", nil)
	insertGame(t, pool, "No Clips", "no-clips", nil)

	clips(t, pool, 2, clipSpec{author: f.alice, game: f.top})
	clips(t, pool, 1, clipSpec{author: f.bob, game: f.top})
	clips(t, pool, 2, clipSpec{author: f.bob, game: f.twinA})
	clips(t, pool, 2, clipSpec{author: f.carol, game: f.twinB})
	clips(t, pool, 1, clipSpec{author: f.alice, game: f.solo})
	clips(t, pool, 1, clipSpec{author: f.carol, game: f.solo})
	clips(t, pool, 1, clipSpec{author: f.alice, game: f.img, kind: MediaImage})
	// Not publicly listed.
	clips(t, pool, 5, clipSpec{author: f.alice, game: f.img, privacy: "private"})
	clips(t, pool, 5, clipSpec{author: f.alice, game: f.img, privacy: "unlisted"})
	clips(t, pool, 5, clipSpec{author: f.alice, game: f.img, status: "processing"})
	clips(t, pool, 5, clipSpec{author: f.disabled, game: f.img})
	clips(t, pool, 5, clipSpec{author: f.disabled})
	// Uncategorised.
	clips(t, pool, 1, clipSpec{author: f.bob})
	clips(t, pool, 1, clipSpec{author: f.alice})
	return f
}

func ids(items []ListItem) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}

func TestListGames(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	f := seedListings(t, env.pool)

	all, more, err := env.svc.ListGames(ctx, MediaVideo, 0, 100)
	if err != nil || more {
		t.Fatalf("ListGames = %v, %v", more, err)
	}
	want := []string{UncategorisedID, f.top, f.solo, f.twinA, f.twinB}
	if !slices.Equal(ids(all), want) {
		t.Fatalf("order = %v, want %v", ids(all), want)
	}
	counts := []int{2, 3, 2, 2, 2}
	for i, item := range all {
		if item.ClipCount != counts[i] {
			t.Errorf("%s clipCount = %d, want %d", item.Name, item.ClipCount, counts[i])
		}
	}
	if u := all[0]; u.Slug != UncategorisedSlug || u.Source != SourceCustom || u.HeroURL != nil || u.SteamGridDBID != nil {
		t.Fatalf("uncategorised entry = %+v", u)
	}

	// Pages of every size concatenate to the same sequence.
	for limit := 1; limit <= 5; limit++ {
		var paged []string
		for offset := 0; ; offset += limit {
			page, more, err := env.svc.ListGames(ctx, MediaVideo, offset, limit)
			testutil.NoError(t, err)
			paged = append(paged, ids(page)...)
			if !more {
				break
			}
		}
		if !slices.Equal(paged, want) {
			t.Fatalf("limit %d: paged = %v", limit, paged)
		}
	}

	images, _, err := env.svc.ListGames(ctx, MediaImage, 0, 100)
	if err != nil || !slices.Equal(ids(images), []string{f.img}) || images[0].ClipCount != 1 {
		t.Fatalf("image games = %+v, %v", images, err)
	}
	everything, _, err := env.svc.ListGames(ctx, MediaAll, 0, 100)
	if err != nil || len(everything) != 6 || everything[0].ID != UncategorisedID {
		t.Fatalf("all media = %v, %v", ids(everything), err)
	}
	if _, _, err := env.svc.ListGames(ctx, "gif", 0, 10); err == nil {
		t.Fatal("bad media accepted")
	}
}

func TestGameDetailAndCreators(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	f := seedListings(t, env.pool)

	detail, err := env.svc.GameDetail(ctx, "zeta", MediaVideo)
	if err != nil || detail.ID != f.top || detail.ClipCount != 3 {
		t.Fatalf("zeta = %+v, %v", detail, err)
	}
	detail, err = env.svc.GameDetail(ctx, "no-clips", MediaVideo)
	if err != nil || detail == nil || detail.ClipCount != 0 {
		t.Fatalf("no clips = %+v, %v", detail, err)
	}
	detail, err = env.svc.GameDetail(ctx, "image", MediaVideo)
	if err != nil || detail.ClipCount != 0 {
		t.Fatalf("image as video = %+v, %v", detail, err)
	}
	for _, slug := range []string{UncategorisedSlug, UncategorisedID} {
		detail, err = env.svc.GameDetail(ctx, slug, MediaVideo)
		if err != nil || detail.ID != UncategorisedID || detail.ClipCount != 2 {
			t.Fatalf("uncategorised = %+v, %v", detail, err)
		}
	}
	if detail, err = env.svc.GameDetail(ctx, "missing", MediaVideo); err != nil || detail != nil {
		t.Fatalf("missing = %+v, %v", detail, err)
	}

	creators, err := env.svc.ListCreators(ctx, f.top, MediaVideo, 12)
	if err != nil || len(creators) != 2 || creators[0].Username != "alice" || creators[0].ClipCount != 2 ||
		creators[1].Username != "bob" || creators[1].ClipCount != 1 {
		t.Fatalf("zeta creators = %+v, %v", creators, err)
	}
	// Equal counts order by username.
	creators, err = env.svc.ListCreators(ctx, f.solo, MediaVideo, 12)
	if err != nil || len(creators) != 2 || creators[0].Username != "alice" || creators[1].Username != "carol" {
		t.Fatalf("alpha creators = %+v, %v", creators, err)
	}
	creators, err = env.svc.ListCreators(ctx, f.solo, MediaVideo, 1)
	if err != nil || len(creators) != 1 {
		t.Fatalf("limit not applied: %+v", creators)
	}
	creators, err = env.svc.ListCreators(ctx, UncategorisedID, MediaVideo, 12)
	if err != nil || len(creators) != 2 || creators[0].Username != "alice" || creators[1].Username != "bob" {
		t.Fatalf("uncategorised creators = %+v, %v", creators, err)
	}
	creators, err = env.svc.ListCreators(ctx, f.img, MediaVideo, 12)
	if err != nil || creators == nil || len(creators) != 0 {
		t.Fatalf("no creators = %#v, %v", creators, err)
	}
}

func TestSearchLocal(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	insertGame(t, env.pool, "100% Orange Juice", "100-orange-juice", nil)
	insertGame(t, env.pool, "100 Orange", "100-orange", nil)
	insertGame(t, env.pool, "snake_case", "snake-case", nil)
	insertGame(t, env.pool, "snakeXcase", "snakexcase", nil)
	insertGame(t, env.pool, `back\slash`, "back-slash", nil)
	for i := range 14 {
		insertGame(t, env.pool, fmt.Sprintf("Mario %02d", 13-i), fmt.Sprintf("mario-%d", i), nil)
	}
	same1 := insertGame(t, env.pool, "Same", "same", nil)
	same2 := insertGame(t, env.pool, "Same", "same-variant", nil)

	tests := []struct {
		q    string
		want []string
	}{
		{"100%", []string{"100% Orange Juice"}},
		{"orange", []string{"100 Orange", "100% Orange Juice"}},
		{"snake_", []string{"snake_case"}},
		{`k\s`, []string{`back\slash`}},
	}
	for _, tt := range tests {
		refs, err := env.svc.SearchLocal(ctx, tt.q)
		testutil.NoError(t, err)
		var names []string
		for _, ref := range refs {
			names = append(names, ref.Name)
		}
		if !slices.Equal(names, tt.want) {
			t.Errorf("SearchLocal(%q) = %q, want %q", tt.q, names, tt.want)
		}
	}
	refs, err := env.svc.SearchLocal(ctx, "MARIO")
	if err != nil || len(refs) != 12 || refs[0].Name != "Mario 00" || refs[11].Name != "Mario 11" {
		t.Fatalf("limit/order: %d refs, %v", len(refs), err)
	}
	refs, err = env.svc.SearchLocal(ctx, "same")
	wantSame := []string{same1, same2}
	slices.Sort(wantSame)
	if err != nil || len(refs) != 2 || refs[0].ID != wantSame[0] || refs[1].ID != wantSame[1] {
		t.Fatalf("id tie-break: %+v", refs)
	}
	if refs, err := env.svc.SearchLocal(ctx, "nothing here"); err != nil || refs == nil || len(refs) != 0 {
		t.Fatalf("no match = %#v, %v", refs, err)
	}
}

func TestUserGames(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "owner"})
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	older := insertGame(t, env.pool, "Older", "older", nil)
	newest := insertGame(t, env.pool, "Newest", "newest", nil)
	tieB := insertGame(t, env.pool, "Bravo", "bravo", nil)
	tieA := insertGame(t, env.pool, "Alpha", "alpha", nil)
	secret := insertGame(t, env.pool, "Secret", "secret", nil)

	insertClip(t, env.pool, clipSpec{author: user.ID, game: older, published: base})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: older, published: base.Add(time.Hour)})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: newest, published: base.Add(5 * time.Hour), kind: MediaImage})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: tieB, published: base.Add(3 * time.Hour)})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: tieA, published: base.Add(3 * time.Hour)})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: secret, published: base.Add(9 * time.Hour), privacy: "private"})
	insertClip(t, env.pool, clipSpec{author: user.ID, game: older, published: base.Add(10 * time.Hour), status: "processing"})
	insertClip(t, env.pool, clipSpec{author: user.ID, published: base.Add(11 * time.Hour)}) // uncategorised

	items, more, err := env.svc.UserGames(ctx, user.ID, false, 0, 24)
	if err != nil || more {
		t.Fatalf("UserGames: %v %v", more, err)
	}
	var got []string
	for _, item := range items {
		got = append(got, item.ID)
	}
	if want := []string{newest, tieA, tieB, older}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if items[3].ClipCount != 2 || !time.Time(items[3].LastClippedAt).Equal(base.Add(time.Hour)) {
		t.Fatalf("older = %+v", items[3])
	}

	items, _, err = env.svc.UserGames(ctx, user.ID, true, 0, 24)
	if err != nil || len(items) != 5 || items[0].ID != secret {
		t.Fatalf("owner view = %+v, %v", items, err)
	}
	page, more, err := env.svc.UserGames(ctx, user.ID, true, 1, 2)
	if err != nil || !more || len(page) != 2 || page[0].ID != newest || page[1].ID != tieA {
		t.Fatalf("page = %+v, %v, %v", page, more, err)
	}
	// A disabled author lists nothing.
	testutil.Exec(t, env.pool, `update "user" set status = 'disabled', disabled_at = now() where id = $1`, user.ID)
	if items, _, err = env.svc.UserGames(ctx, user.ID, true, 0, 24); err != nil || len(items) != 0 {
		t.Fatalf("disabled = %+v, %v", items, err)
	}
}

func TestListAdmin(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, env.pool, testutil.UserOptions{})
	zed := insertGame(t, env.pool, "Zed", "zed", nil) // custom
	alpha := insertGame(t, env.pool, "Alpha", "alpha", new(int32(1)))
	beta := insertGame(t, env.pool, "Beta", "beta", new(int32(2)))
	insertClip(t, env.pool, clipSpec{author: user.ID, game: beta, privacy: "private", status: "failed"})

	items, err := env.svc.ListAdmin(ctx)
	if err != nil || !slices.Equal(ids(items), []string{zed, alpha, beta}) || items[2].ClipCount != 1 {
		t.Fatalf("ListAdmin = %+v, %v", items, err)
	}
	item, err := env.svc.AdminGame(ctx, beta)
	if err != nil || item.ClipCount != 1 {
		t.Fatalf("AdminGame = %+v, %v", item, err)
	}
}

// A name finds its game whatever else is in the request: alone, among names that
// match nothing, and with the stored keys missing.
func TestLookupIsIndependentOfTheBatch(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	author := testutil.CreateUser(t, env.pool, testutil.UserOptions{})
	halfLife := insertGame(t, env.pool, "Half-Life", "half-life", nil)
	spoken := insertGame(t, env.pool, "Tom Clancy's Rainbow Six® Siege", "siege", nil)
	pokemon := insertGame(t, env.pool, "POKÉMON: Legends™ – Arceus", "pokemon", nil)
	wide := insertGame(t, env.pool, "ＦＩＮＡＬ　ＦＡＮＴＡＳＹ Ⅶ", "final-fantasy-vii", nil)
	witcher := insertGame(t, env.pool, "Ведьмак 3: Дикая Охота", "game", nil)
	genshin := insertGame(t, env.pool, "《原神》", "game-variant", nil)
	renamed := insertGame(t, env.pool, "Counter-Strike 2", "counter-strike-2", nil)
	insertClip(t, env.pool, clipSpec{author: author.ID, game: renamed, snapshot: "Counter-Strike: Global Offensive", privacy: "private"})
	shout := insertGame(t, env.pool, "!!!", "game-variant-2", nil)
	insertGame(t, env.pool, "???", "game-variant-3", nil)

	wants := []struct{ query, gameID, reason string }{
		{"Half Life", halfLife, ReasonIndexedNormalized},
		{"HALF_LIFE", halfLife, ReasonIndexedNormalized},
		{"half-life", halfLife, ReasonIndexedExact},
		{"tom clancy s rainbow six siege", spoken, ReasonIndexedNormalized},
		{"pokémon legends arceus", pokemon, ReasonIndexedNormalized},
		{"Pokemon Legends Arceus", "", ReasonNoMatch}, // another letter, not another spelling
		{"Final Fantasy VII", wide, ReasonIndexedNormalized},
		{"ВЕДЬМАК 3 — дикая охота", witcher, ReasonIndexedNormalized},
		{"原神", genshin, ReasonIndexedNormalized},
		{"counter strike global offensive", renamed, ReasonIndexedNormalized},
		{"!!!", shout, ReasonIndexedExact},
		{"...", "", ReasonNoMatch},
		{"Half", "", ReasonNoMatch},
	}
	check := func(when string) {
		t.Helper()
		all := make([]string, len(wants))
		for i, want := range wants {
			all[i] = want.query
		}
		batch, err := env.svc.LookupByName(ctx, all, "")
		testutil.NoError(t, err)
		for i, want := range wants {
			alone, err := env.svc.LookupByName(ctx, []string{want.query}, "")
			testutil.NoError(t, err)
			suggested, err := env.svc.MatchNames(ctx, []NameQuery{{Name: "Unknown", Aliases: []string{want.query}}}, "")
			testutil.NoError(t, err)
			for from, got := range map[string]*Ref{"alone": alone[0].Game, "batch": batch[i].Game, "suggestion": suggested[0].Game} {
				if id := refID(got); id != want.gameID {
					t.Errorf("%s, %s: %q found %q, want %q", when, from, want.query, id, want.gameID)
				}
			}
			if alone[0].Reason != want.reason || batch[i].Reason != want.reason {
				t.Errorf("%s: %q reasons %s and %s, want %s", when, want.query, alone[0].Reason, batch[i].Reason, want.reason)
			}
		}
	}
	check("before the keys are stored")
	testutil.NoError(t, env.svc.fillNameKeys(ctx))
	if gameCount(t, env.pool, `name_key is null`) != 0 || testutil.Value[int](t, env.pool, `select count(*) from clip where game_key is null`) != 0 {
		t.Fatal("keys are still missing")
	}
	check("with stored keys")
}

// An index entry holds no more than about 2700 bytes, and compatibility forms can
// grow: U+FDFA alone becomes 18 characters.
func TestLookupOfLongNames(t *testing.T) {
	env := newTestEnv(t)
	long := func(end string) string {
		var name strings.Builder
		for i := range 200 {
			fmt.Fprintf(&name, "\uFDFA%c", 0x4E00+i*7)
		}
		return name.String() + end
	}
	first := insertGame(t, env.pool, long("one"), "first", nil)
	second := insertGame(t, env.pool, long("Two!"), "second", nil)
	testutil.NoError(t, env.svc.fillNameKeys(t.Context()))
	got, err := env.svc.LookupByName(t.Context(), []string{long("ONE"), long("two"), long("three")}, "")
	testutil.NoError(t, err)
	if refID(got[0].Game) != first || refID(got[1].Game) != second || got[2].Game != nil {
		t.Fatalf("long names found %v, %v, %v", got[0].Game, got[1].Game, got[2].Game)
	}
}

// The aliases of one suggestion must not cost another one its match.
func TestMatchNamesLimitsAliasesPerName(t *testing.T) {
	env := newTestEnv(t)
	target := insertGame(t, env.pool, "Half-Life", "half-life", nil)
	queries := make([]NameQuery, 5)
	for i := range queries {
		queries[i].Name = fmt.Sprintf("Unknown %d", i)
		for j := range matchMaxAliases - 1 {
			queries[i].Aliases = append(queries[i].Aliases, fmt.Sprintf("Unknown %d alias %d", i, j))
		}
	}
	queries[4].Aliases = append(queries[4].Aliases, "Half Life")
	queries[3].Aliases = append(queries[3].Aliases, "Another", "Half Life") // one too many
	got, err := env.svc.MatchNames(t.Context(), queries, "")
	testutil.NoError(t, err)
	for i, want := range []string{"", "", "", "", target} {
		if refID(got[i].Game) != want {
			t.Errorf("suggestion %d matched %+v, want %q", i, got[i].Game, want)
		}
	}
}

func refID(ref *Ref) string {
	if ref == nil {
		return ""
	}
	return ref.ID
}

// Every write of a game name stores the key that lookups select by.
func TestNameKeysFollowNames(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	_, st, _ := mediatest.Setup(t, env.pool, nil)
	env.svc.storage = st
	checkKeys := func(want string) {
		t.Helper()
		var name string
		var key *string
		testutil.NoError(t, env.pool.QueryRow(ctx, `select name, name_key from game order by created_at desc limit 1`).Scan(&name, &key))
		if key == nil || *key != want || *key != normalizedNameKey(name) {
			t.Fatalf("%q has key %q, want %q", name, deref(key), want)
		}
	}
	custom, err := env.svc.CreateCustom(ctx, CustomGame{Name: "Ōkami: Remastered"})
	testutil.NoError(t, err)
	checkKeys("ōkami remastered")
	_, err = env.svc.Update(ctx, custom.ID, UpdateInput{Name: new("Ōkami (HD)")})
	testutil.NoError(t, err)
	checkKeys("ōkami hd")

	env.sgdbGame(100, "NieR:Automata™", nil)
	_, err = env.svc.GetBySteamGridDBID(ctx, 100)
	testutil.NoError(t, err)
	checkKeys("nier automata")
	env.sgdbGame(100, "NieR\u00a0Replicant", nil)
	env.clock.Advance(refreshInterval + time.Minute)
	_, err = env.svc.GetBySteamGridDBID(ctx, 100)
	testutil.NoError(t, err)
	env.svc.refreshWG.Wait()
	checkKeys("nier replicant")

	found, err := env.svc.LookupByName(ctx, []string{"okami hd", "ōkami/hd", "nier: replicant"}, "")
	testutil.NoError(t, err)
	if found[0].Game != nil || refID(found[1].Game) != custom.ID || found[2].Game == nil {
		t.Fatalf("lookups after the renames: %+v", found)
	}
}

// More rows than one batch, and a row renamed by a writer that stored its key.
func TestFillNameKeys(t *testing.T) {
	env := newTestEnv(t)
	author := testutil.CreateUser(t, env.pool, testutil.UserOptions{})
	testutil.Exec(t, env.pool, `insert into game (source, name, slug)
		select 'custom', 'Game #' || i, 'game-' || i from generate_series(1, 1200) i`)
	testutil.Exec(t, env.pool, `insert into clip (author_id, title, game_id, game)
		select $1, 'clip', id, name || '!' from game`, author.ID)
	testutil.Exec(t, env.pool, `insert into clip (author_id, title, game) values ($1, 'no game row', 'Typed')`, author.ID)
	testutil.Exec(t, env.pool, `update game set name_key = 'kept' where name = 'Game #7'`)
	before := testutil.Value[string](t, env.pool, `select max(updated_at)::text from clip`)

	env.svc.Start()
	env.svc.refreshWG.Wait()
	wrong := testutil.Value[int](t, env.pool, `select count(*) from game
		where name_key is distinct from case name when 'Game #7' then 'kept' else 'game ' || substr(name, 7) end`)
	wrongClips := testutil.Value[int](t, env.pool, `select count(*) from clip where game_id is not null
		and game_key is distinct from 'game ' || substr(game, 7, length(game) - 7)`)
	if wrong != 0 || wrongClips != 0 {
		t.Fatalf("%d games and %d clips have a wrong key", wrong, wrongClips)
	}
	if after := testutil.Value[string](t, env.pool, `select max(updated_at)::text from clip`); after != before {
		t.Fatalf("filling keys changed updated_at from %s to %s", before, after)
	}
}

func TestAvailableSlug(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	hades := insertGame(t, pool, "Hades", "hades", new(int32(77)))
	insertGame(t, pool, "Hades Variant", "hades-variant", nil)
	insertGame(t, pool, "Hadeser", "hadeser", nil) // a prefix that is not "hades-"
	// Added before the lookup route's segment was reserved.
	lookup := insertGame(t, pool, "Lookup", "lookup", new(int32(79)))

	tests := []struct {
		name    string
		exclude SlugExclude
		want    string
	}{
		{"Hades", SlugExclude{}, "hades-variant-2"},
		{"Hades", SlugExclude{GameID: hades}, "hades"},
		{"Hades", SlugExclude{SteamGridDBID: new(int32(77))}, "hades"},
		{"Hades", SlugExclude{SteamGridDBID: new(int32(78))}, "hades-variant-2"},
		{"Hadeser", SlugExclude{}, "hadeser-variant"},
		{"Celeste", SlugExclude{}, "celeste"},
		{"Search", SlugExclude{}, "search-variant"},
		{" SEARCH! ", SlugExclude{GameID: hades}, "search-variant"},
		{"Search Party", SlugExclude{}, "search-party"},
		{"Uncategorised", SlugExclude{}, "uncategorised-variant"},
		{UncategorisedID, SlugExclude{}, UncategorisedID + "-variant"},
		{"Lookup", SlugExclude{}, "lookup-variant"},
		{"Lookup", SlugExclude{GameID: lookup}, "lookup"},
		{"Lookup", SlugExclude{SteamGridDBID: new(int32(79))}, "lookup"},
	}
	for _, tt := range tests {
		got, err := AvailableSlug(ctx, pool, tt.name, tt.exclude)
		if err != nil || got != tt.want {
			t.Errorf("AvailableSlug(%q, %+v) = %q, %v; want %q", tt.name, tt.exclude, got, err, tt.want)
		}
	}

	// A writer that loses the race for a slug retries with the next one.
	attempts := 0
	err := WithAvailableSlug(ctx, pool, "Celeste", SlugExclude{}, func(slug string) error {
		attempts++
		if attempts == 1 {
			insertGame(t, pool, "Celeste (other writer)", slug, nil)
		}
		_, err := pool.Exec(ctx, `insert into game (source, name, slug) values ('custom', 'Celeste', $1)`, slug)
		return err
	})
	if err != nil || attempts != 2 || gameCount(t, pool, `slug = 'celeste-variant'`) != 1 {
		t.Fatalf("retry: attempts %d, err %v", attempts, err)
	}
	// The last attempt uses a random suffix; other errors are not retried.
	var slugs []string
	err = WithAvailableSlug(ctx, pool, "Celeste", SlugExclude{}, func(slug string) error {
		slugs = append(slugs, slug)
		return &pgconnUnique
	})
	if !db.IsUniqueViolation(err) || len(slugs) != 3 || !strings.HasPrefix(slugs[2], "celeste-") || strings.Contains(slugs[2], "variant") {
		t.Fatalf("exhausted retries: %v, %q", err, slugs)
	}
	calls := 0
	boom := errors.New("boom")
	if err := WithAvailableSlug(ctx, pool, "X", SlugExclude{}, func(string) error { calls++; return boom }); !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("non-unique error retried: %d", calls)
	}
}

func TestAssetDeletions(t *testing.T) {
	gameID := "0f1e2d3c-4b5a-4978-8695-a4b3c2d1e0f9"
	key := "0f/1e/" + gameID + "/hero-0123456789abcdef0123456789abcdef.webp"
	path := storage.GameAssetURL(key, time.UnixMilli(1700000000000))
	if path != "/api/v1/assets/games/"+key+"?v=loyw3v28" {
		t.Fatalf("GameAssetURL = %q", path)
	}
	if !storage.IsGameAssetKey(key) || storage.IsGameAssetKey("../"+key) {
		t.Fatalf("game asset key mismatch")
	}
	str := func(s string) *string { return &s }
	tests := []struct {
		name     string
		role     string
		previous *string
		retained string
		want     string
	}{
		{"uploaded hero", RoleHero, str(path), "", key},
		{"unversioned", RoleHero, str(storage.GameAssetPathPrefix + key), "", key},
		{"retained", RoleHero, str(path), strings.ToUpper(key), ""},
		{"nil", RoleHero, nil, "", ""},
		{"steamgriddb url", RoleHero, str("https://cdn2.steamgriddb.com/hero/x.png"), "", ""},
		{"legacy prefix", RoleHero, str("/api/assets/games/" + key), "", ""},
		{"other role", RoleGrid, str(path), "", ""},
		{"other game", RoleHero, str(strings.Replace(path, gameID, "11111111-1111-4111-8111-111111111111", 1)), "", ""},
		{"bad version", RoleHero, str(storage.GameAssetPathPrefix + "0f/1e/" + gameID + "/hero-xyz.webp"), "", ""},
		{"user asset", RoleHero, str("/api/v1/assets/users/" + key), "", ""},
	}
	for _, tt := range tests {
		got := assetDeletions(gameID, tt.role, tt.previous, tt.retained, "replaced")
		switch {
		case tt.want == "" && len(got) != 0:
			t.Errorf("%s: got %+v, want none", tt.name, got)
		case tt.want != "" && (len(got) != 1 || got[0].Key != tt.want || got[0].Namespace != "assets" ||
			got[0].Source.Type != "game-asset" || got[0].Source.ID != gameID || got[0].Reason != "replaced"):
			t.Errorf("%s: got %+v, want key %s", tt.name, got, tt.want)
		}
	}
}

func TestAdminMutations(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	user := testutil.CreateUser(t, env.pool, testutil.UserOptions{})

	_, st, _ := mediatest.Setup(t, env.pool, nil)
	env.svc.storage = st
	path := filepath.Join(t.TempDir(), "art.webp")
	testutil.NoError(t, os.WriteFile(path, []byte("processed image"), 0o600))
	assetKey := func(url *string) string {
		t.Helper()
		key, _, _ := strings.Cut(strings.TrimPrefix(deref(url), storage.GameAssetPathPrefix), "?")
		if exists, err := st.Assets.Exists(key); err != nil || !exists {
			t.Fatalf("stored image %q missing: %v", key, err)
		}
		return key
	}
	created, err := env.svc.CreateCustom(ctx, CustomGame{
		Name: "My Game", Assets: []PreparedAsset{{Role: RoleHero, Path: path, BlurHash: &testBlurHash}},
	})
	testutil.NoError(t, err)
	gameID, heroKey := created.ID, assetKey(created.HeroURL)

	// Replacing an uploaded hero by URL queues the old object; the slug is
	// re-slugified; any edit marks the game custom.
	insertGame(t, env.pool, "Taken", "renamed", nil)
	slug := "  Renamed!  "
	item, err := env.svc.Update(ctx, gameID, UpdateInput{
		Slug:        &slug,
		Assets:      []ArtworkURL{{Role: RoleHero, URL: new("https://cdn2.steamgriddb.com/hero/new.png")}},
		ReleaseDate: httpx.Optional[time.Time]{Set: true, Null: true},
	})
	if err != nil || item.Slug != "renamed-variant" || item.HeroURL == nil || *item.HeroURL != "https://cdn2.steamgriddb.com/hero/new.png" ||
		item.HeroBlurHash == nil || item.Source != SourceCustom {
		t.Fatalf("Update = %+v, %v", item, err)
	}
	checkDeletions := func(wakeups int32, want ...string) {
		t.Helper()
		var keys []string
		err := env.pool.QueryRow(ctx, `select array_agg(storage_key order by storage_key)
			from storage_deletion where namespace = 'assets' and source_type = 'game-asset' and source_id = $1`, gameID).Scan(&keys)
		testutil.NoError(t, err)
		slices.Sort(want)
		if !slices.Equal(keys, want) || env.wakeups.Load() != wakeups {
			t.Fatalf("queued %v, wakeups %d, want %v and %d", keys, env.wakeups.Load(), want, wakeups)
		}
	}
	checkDeletions(1, heroKey)
	if _, err := env.svc.Update(ctx, "11111111-1111-4111-8111-111111111111", UpdateInput{Slug: &slug}); !isStatus(err, 404) {
		t.Fatalf("unknown game update err = %v", err)
	}

	// Uploading over a URL queues nothing; uploading again queues the first
	// upload but never the new key.
	uploadGrid := func() string {
		t.Helper()
		updated, err := env.svc.UploadAsset(ctx, gameID, PreparedAsset{Role: RoleGrid, Path: path, BlurHash: &testBlurHash})
		testutil.NoError(t, err)
		if deref(updated.GridBlurHash) != testBlurHash {
			t.Fatal("missing grid placeholder")
		}
		return assetKey(updated.GridURL)
	}
	gridKey1 := uploadGrid()
	checkDeletions(1, heroKey)
	gridKey2 := uploadGrid()
	checkDeletions(2, heroKey, gridKey1)

	// A failed enqueue must roll back the asset change without waking the
	// worker. Retrying the removal must still find and retire gridKey2.
	testutil.Exec(t, env.pool, `alter table storage_deletion add constraint fail_enqueue check (false) not valid`)
	if err := env.svc.RemoveAsset(ctx, gameID, RoleGrid); err == nil {
		t.Fatal("RemoveAsset succeeded despite a failed enqueue")
	}
	checkDeletions(2, heroKey, gridKey1)
	testutil.Exec(t, env.pool, `alter table storage_deletion drop constraint fail_enqueue`)
	testutil.NoError(t, env.svc.RemoveAsset(ctx, gameID, RoleGrid))
	item, err = env.svc.AdminGame(ctx, gameID)
	if err != nil || item == nil || item.GridURL != nil || item.GridBlurHash != nil {
		t.Fatalf("RemoveAsset = %+v, %v", item, err)
	}
	checkDeletions(3, heroKey, gridKey1, gridKey2)

	// A game with clips cannot be deleted.
	clip := insertClip(t, env.pool, clipSpec{author: user.ID, game: gameID, status: "failed"})
	if err := env.svc.Delete(ctx, gameID); !isStatus(err, 409) {
		t.Fatalf("Delete with clips err = %v", err)
	} else if apiErr, _ := httpx.AsError(err); apiErr.Code != "game_has_clips" {
		t.Fatalf("code = %s", apiErr.Code)
	}
	testutil.Exec(t, env.pool, `delete from clip where id = $1`, clip)
	if err := env.svc.Delete(ctx, gameID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if gameCount(t, env.pool, `id = $1`, gameID) != 0 {
		t.Fatal("game not deleted")
	}
	if err := env.svc.Delete(ctx, gameID); !isStatus(err, 404) {
		t.Fatalf("second Delete err = %v", err)
	}
}

var pgconnUnique = pgconn.PgError{Code: db.CodeUniqueViolation}

func isStatus(err error, status int) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Status == status
}

func TestKeyedMutex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var locks keyedMutex
		ctx := t.Context()
		unlock, err := locks.lock(ctx, "a")
		testutil.NoError(t, err)
		// Another key is not blocked.
		unlockB, err := locks.lock(ctx, "b")
		testutil.NoError(t, err)
		unlockB()
		// The same key waits until unlocked, or until the context ends.
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		if _, err := locks.lock(short, "a"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("lock while held = %v", err)
		}
		acquired := false
		go func() {
			release, err := locks.lock(ctx, "a")
			if err != nil {
				t.Error(err)
				return
			}
			acquired = true
			release()
		}()
		synctest.Wait()
		if acquired {
			t.Fatal("two holders for the same game")
		}
		unlock()
		synctest.Wait()
		if !acquired || len(locks.locks) != 0 {
			t.Fatal("waiter did not acquire and release the lock")
		}
	})
}
