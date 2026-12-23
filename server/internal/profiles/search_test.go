package profiles

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// legacySearchClips is the single-statement clip search the tiered one
// replaced, kept as the reference its results must equal.
func legacySearchClips(ctx context.Context, s *Service, pattern string, limit int) ([]clips.Clip, error) {
	q := clips.Query{Limit: limit}
	clips.PublicListing(&q.Where, clips.MediaVideo)
	p := q.Where.Arg(pattern)
	q.Where.And("c.title ilike " + p + " or c.description ilike " + p + " or u.username ilike " + p +
		" or g.name ilike " + p + " or c.game ilike " + p)
	q.OrderBy = `case
			when c.title ilike ` + p + ` then 0
			when u.username ilike ` + p + ` then 1
			when g.name ilike ` + p + ` or c.game ilike ` + p + ` then 2
			when c.description ilike ` + p + ` then 3
			else 4
		end, c.published_at desc, c.id`
	return s.clips.List(ctx, &q)
}

// referenceSearchLocalGames says plainly what searchLocalGames computes: every
// visible clip of a matching game counts, whichever name it carries.
func referenceSearchLocalGames(ctx context.Context, s *Service, pattern, media string, limit int) ([]games.ListItem, error) {
	rows, err := s.pool.Query(ctx,
		`select `+games.RefColumns+`, count(*)::int as clip_count
		 from clip c
		 join "user" u on u.id = c.author_id
		 join game g on g.id = c.game_id
		 where `+visibleClipsSQL(media)+`
		   and (g.name ilike $1 or g.slug ilike $1 or g.id in (
			select c.game_id from clip c join "user" u on u.id = c.author_id
			where `+visibleClipsSQL(clips.MediaAll)+` and c.game ilike $1))
		 group by g.id
		 order by clip_count desc, g.name, g.id
		 limit $2`, pattern, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, games.ScanListItem)
}

// searchCorpus is the vocabulary of the generated rows. Few, short pieces
// make random queries hit several ranks at once; the odd characters check
// that %, _ and \ stay literal and that matching ignores case.
var searchCorpus = []string{
	"ace", "Ace", "clutch", "CLUTCH", "zen", "vel", "dra", "ka", "lo", "mi",
	"tor", "ren", "qu", "ix", "100%", "50_50", `back\slash`, "a_b", "x%y", "ÄÖü", "naïve",
}

// rareCorpus never appears in titles, so a query for it skips the title
// rank and lands on the later ranks, where the exclusions between game
// name, snapshot and description matter. "usr" is also used in usernames.
var rareCorpus = []string{"sno", "wyx", "Plo", "usr"}

var nonTitleCorpus = append(append([]string(nil), searchCorpus...), rareCorpus...)

func corpusText(r *rand.Rand, words int) string { return wordsFrom(r, searchCorpus, words) }

func wordsFrom(r *rand.Rand, corpus []string, words int) string {
	parts := make([]string, words)
	for i := range parts {
		parts[i] = corpus[r.IntN(len(corpus))]
	}
	return strings.Join(parts, []string{" ", "", "-", " "}[r.IntN(4)])
}

type searchFixture struct {
	svc  *Service
	text []string // every generated string, for substring queries
}

// newSearchFixture fills a database with users, games and clips whose
// titles, descriptions, usernames, game names, slugs and snapshots overlap,
// in every visibility state, with tied and missing publish times.
func newSearchFixture(t *testing.T, seed uint64) *searchFixture {
	t.Helper()
	ctx := context.Background()
	pool := testutil.DB(t)
	r := rand.New(rand.NewPCG(seed, 1))
	f := &searchFixture{}

	var userIDs []string
	for i := range 40 {
		name := strings.NewReplacer(" ", "_", "-", "_").Replace(wordsFrom(r, nonTitleCorpus, 1+r.IntN(2))) + fmt.Sprint(i)
		var disabled *time.Time
		if i%9 == 0 {
			now := time.Now()
			disabled = &now
		}
		var id string
		testutil.NoError(t, pool.QueryRow(ctx,
			`insert into "user" (username, disabled_at) values ($1, $2) returning id`, name, disabled,
		).Scan(&id))
		userIDs = append(userIDs, id)
		f.text = append(f.text, name)
	}
	type gameRow struct{ id, name string }
	var gameRows []gameRow
	// The last games get no visible video clips: none at all, or only
	// hidden ones, so a matching name must not list them.
	for i := range 16 {
		name := wordsFrom(r, nonTitleCorpus, 1+r.IntN(2))
		slug := strings.ToLower(corpusText(r, 1)) + fmt.Sprintf("-%d", i)
		var id string
		testutil.NoError(t, pool.QueryRow(ctx,
			`insert into game (source, name, name_key, slug) values ('custom', $1, $2, $3) returning id`, name, *games.NameKey(&name), slug,
		).Scan(&id))
		gameRows = append(gameRows, gameRow{id, name})
		f.text = append(f.text, name, slug)
	}

	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	var rows [][]any
	for range 700 {
		title := corpusText(r, 1+r.IntN(3))
		var description, snapshot, gameID *string
		if r.IntN(3) == 0 {
			d := wordsFrom(r, nonTitleCorpus, 2+r.IntN(3))
			description = &d
			f.text = append(f.text, d)
		}
		visibleGames := gameRows[:12]
		switch k := r.IntN(10); {
		case k < 5: // the snapshot is the game's name
			g := visibleGames[r.IntN(len(visibleGames))]
			gameID, snapshot = &g.id, &g.name
		case k < 8: // a snapshot that differs from the game's name
			g := visibleGames[r.IntN(len(visibleGames))]
			s := wordsFrom(r, nonTitleCorpus, 1)
			gameID, snapshot = &g.id, &s
			f.text = append(f.text, s)
		case k < 9: // no game, a typed name
			s := wordsFrom(r, nonTitleCorpus, 1)
			snapshot = &s
		}
		// Few distinct times so ties fall back to the id; some unpublished.
		var published *time.Time
		if r.IntN(25) != 0 {
			p := base.Add(time.Duration(r.IntN(40)) * time.Hour)
			published = &p
		}
		status := "ready"
		if r.IntN(8) == 0 {
			status = []string{"pending", "processing", "failed"}[r.IntN(3)]
		}
		privacy := "public"
		if r.IntN(8) == 0 {
			privacy = []string{"unlisted", "private"}[r.IntN(2)]
		}
		kind := "video"
		if r.IntN(6) == 0 {
			kind = "image"
		}
		var gameKey *string
		if gameID != nil && snapshot != nil {
			gameKey = games.NameKey(snapshot)
		}
		rows = append(rows, []any{userIDs[r.IntN(len(userIDs))], title, description, snapshot, gameID, gameKey, kind, status, privacy, published})
		f.text = append(f.text, title)
	}
	// Each boundary token below is in no generated text. Its newest clip
	// matches it in a higher rank and also in a lower one; three older
	// clips match only in the lower rank. A rank that forgot to exclude the
	// higher rank's matches would spend a page slot of three on the clip
	// already returned, and the page would come up short.
	boundaryUser := func(name string) string {
		return testutil.Value[string](t, pool, `insert into "user" (username) values ($1) returning id`, name)
	}
	var boundaryGame string
	testutil.NoError(t, pool.QueryRow(ctx,
		`insert into game (source, name, name_key, slug) values ('custom', 'jqg game', 'jqg game', 'jqg-game') returning id`,
	).Scan(&boundaryGame))
	plainAuthor := userIDs[1]
	type boundaryClip struct {
		author, title string
		description   any
		snapshot      any
		gameID        any
	}
	boundaries := []struct{ newest, older boundaryClip }{
		// title over username
		{boundaryClip{author: boundaryUser("jqt_u"), title: "jqt"}, boundaryClip{author: "jqt_u", title: "plain"}},
		// title over game snapshot
		{boundaryClip{author: plainAuthor, title: "jqx", snapshot: "jqx"}, boundaryClip{author: plainAuthor, title: "plain", snapshot: "jqx"}},
		// title over description
		{boundaryClip{author: plainAuthor, title: "jqy", description: "jqy"}, boundaryClip{author: plainAuthor, title: "plain", description: "jqy"}},
		// username over game snapshot
		{boundaryClip{author: boundaryUser("jqv_u"), title: "plain", snapshot: "jqv"}, boundaryClip{author: plainAuthor, title: "plain", snapshot: "jqv"}},
		// username over description
		{boundaryClip{author: boundaryUser("jqz_u"), title: "plain", description: "jqz"}, boundaryClip{author: plainAuthor, title: "plain", description: "jqz"}},
		// game name over description
		{boundaryClip{author: plainAuthor, title: "plain", description: "jqg", gameID: boundaryGame}, boundaryClip{author: plainAuthor, title: "plain", description: "jqg"}},
		// game snapshot over description
		{boundaryClip{author: plainAuthor, title: "plain", description: "kwq", snapshot: "kwq"}, boundaryClip{author: plainAuthor, title: "plain", description: "kwq"}},
	}
	authorIDs := map[string]string{}
	for _, b := range boundaries {
		if b.newest.author != plainAuthor {
			authorIDs[b.older.author] = b.newest.author
		}
	}
	for _, b := range boundaries {
		for i, c := range []boundaryClip{b.newest, b.older, b.older, b.older} {
			author := c.author
			if id, ok := authorIDs[author]; ok {
				author = id
			}
			var gameKey any
			if c.gameID != nil && c.snapshot != nil {
				s := c.snapshot.(string)
				gameKey = games.NameKey(&s)
			}
			rows = append(rows, []any{author, c.title, c.description, c.snapshot, c.gameID, gameKey, "video", "ready", "public",
				base.Add(time.Duration(100-i) * time.Hour)})
		}
	}
	// Games 12 and 13 have only clips nobody may list; 14 and 15 none.
	for i, hidden := range [][3]string{{"image", "ready", "public"}, {"video", "ready", "private"}, {"video", "processing", "public"}} {
		g := gameRows[12+i%2]
		rows = append(rows, []any{userIDs[1], "hidden", nil, g.name, g.id, games.NameKey(&g.name), hidden[0], hidden[1], hidden[2], base})
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"clip"},
		[]string{"author_id", "title", "description", "game", "game_id", "game_key", "media_kind", "status", "privacy", "published_at"},
		pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}
	testutil.Exec(t, pool, `analyze`)
	gameService := games.New(games.Options{Pool: pool, Logger: logx.Discard()})
	t.Cleanup(gameService.Close)
	f.svc = New(pool, gameService, logx.Discard())
	return f
}

// queries returns n search strings: substrings of the generated text (one
// to six characters, case flipped at random), corpus words, LIKE
// metacharacters alone, and strings that match nothing.
func (f *searchFixture) queries(r *rand.Rand, n int) []string {
	out := []string{"%", "_", `\`, "%%", "a", "A", "ace", "zz", "no such thing",
		"jqt", "jqx", "jqy", "jqv", "jqz", "jqg", "kwq", "KWQ"}
	for len(out) < n {
		switch r.IntN(6) {
		case 0:
			out = append(out, nonTitleCorpus[r.IntN(len(nonTitleCorpus))])
		case 1:
			out = append(out, string("%_\\aeAx"[r.IntN(7)])+string("%_\\0lz"[r.IntN(6)]))
		default:
			runes := []rune(f.text[r.IntN(len(f.text))])
			start := r.IntN(len(runes))
			end := min(len(runes), start+1+r.IntN(6))
			q := string(runes[start:end])
			if r.IntN(2) == 0 {
				q = strings.ToUpper(q)
			}
			if strings.TrimSpace(q) == "" {
				continue
			}
			out = append(out, strings.TrimSpace(q))
		}
	}
	return out
}

// TestSearchMatchesReference compares the tiered clip search with the single
// statement it replaced and the local game search with a plain formulation, on
// a few hundred random queries at several page sizes.
func TestSearchMatchesReference(t *testing.T) {
	ctx := context.Background()
	f := newSearchFixture(t, 7)
	r := rand.New(rand.NewPCG(11, 3))
	nonEmpty := 0
	for _, q := range f.queries(r, 300) {
		pattern := "%" + games.EscapeLike(q) + "%"
		for _, limit := range []int{1, 3, 8, 20} {
			want, err := legacySearchClips(ctx, f.svc, pattern, limit)
			testutil.NoError(t, err)
			got, err := f.svc.searchClips(ctx, pattern, clips.MediaVideo, limit)
			testutil.NoError(t, err)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("searchClips(%q, %d) = %v, want %v", q, limit, clipIDs(got), clipIDs(want))
			}
			if len(want) > 0 {
				nonEmpty++
			}

			media := []string{clips.MediaVideo, clips.MediaImage, clips.MediaAll}[r.IntN(3)]
			wantGames, err := referenceSearchLocalGames(ctx, f.svc, pattern, media, limit)
			testutil.NoError(t, err)
			gotGames, err := f.svc.searchLocalGames(ctx, pattern, media, limit)
			testutil.NoError(t, err)
			if !reflect.DeepEqual(gotGames, wantGames) {
				t.Errorf("searchLocalGames(%q, %s, %d) = %v, want %v", q, media, limit, gotGames, wantGames)
			}
		}
	}
	// Guard against a fixture that tests nothing.
	if nonEmpty < 400 {
		t.Fatalf("only %d of 1200 searches found clips", nonEmpty)
	}
}

func clipIDs(cs []clips.Clip) []string {
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.ID
	}
	return ids
}

// A search for a game's old name must report the count its page shows.
func TestSearchByOldGameNameCountsEveryClip(t *testing.T) {
	ctx := t.Context()
	pool := testutil.DB(t)
	gameService := games.New(games.Options{Pool: pool, SteamGridDB: games.NewClient(games.ClientOptions{}), Logger: logx.Discard()})
	t.Cleanup(gameService.Close)
	svc := New(pool, gameService, logx.Discard())
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	disabled := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})
	testutil.Exec(t, pool, `update "user" set disabled_at = now() where id = $1`, disabled.ID)
	game := testutil.Value[string](t, pool, `insert into game (source, name, name_key, slug) values ('custom', 'Counter-Strike 2', 'counter strike 2', 'counter-strike-2') returning id`)
	clip := func(authorID, snapshot, kind, status, privacy string) {
		testutil.Exec(t, pool, `insert into clip (author_id, title, game_id, game, game_key, media_kind, status, privacy, published_at)
			values ($1, 'clip', $2, $3, $4, $5, $6, $7, now())`, authorID, game, snapshot, games.NameKey(&snapshot), kind, status, privacy)
	}
	clip(author.ID, "Global Offensive", "video", "ready", "public")
	for range 3 {
		clip(author.ID, "Counter-Strike 2", "video", "ready", "public")
	}
	clip(author.ID, "Global Offensive", "image", "ready", "public")
	clip(author.ID, "Counter-Strike 2", "video", "ready", "private")
	clip(author.ID, "Counter-Strike 2", "video", "processing", "public")
	clip(disabled.ID, "Counter-Strike 2", "video", "ready", "public")
	// Names nobody may see on a clip do not find the game.
	clip(author.ID, "Codename Secret", "video", "ready", "private")
	clip(disabled.ID, "Codename Removed", "video", "ready", "public")

	for media, count := range map[string]int{clips.MediaVideo: 4, clips.MediaImage: 1, clips.MediaAll: 5} {
		page, err := gameService.GameDetail(ctx, "counter-strike-2", media)
		if err != nil || page.ClipCount != count {
			t.Fatalf("game page of %s: %+v, %v", media, page, err)
		}
		for _, q := range []string{"global offensive", "counter-strike"} {
			found, err := svc.Search(ctx, SearchOptions{Query: q, Media: media, Limit: 8, WantGames: true})
			testutil.NoError(t, err)
			if len(found.Games) != 1 || found.Games[0].ClipCount != count {
				t.Errorf("search %q in %s = %+v, want %d clips", q, media, found.Games, count)
			}
		}
		found, err := svc.Search(ctx, SearchOptions{Query: "codename", Media: media, Limit: 8, WantGames: true})
		if err != nil || len(found.Games) != 0 {
			t.Errorf("hidden names in %s found %+v, %v", media, found.Games, err)
		}
	}
}
