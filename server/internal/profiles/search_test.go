package profiles

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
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

// legacySearchLocalGames is the local game search the two-part statement
// replaced, kept as its reference.
func legacySearchLocalGames(ctx context.Context, s *Service, pattern, media string, limit int) ([]games.ListItem, error) {
	rows, err := s.pool.Query(ctx,
		`select `+games.RefColumns+`, count(*)::int as clip_count
		 from clip c
		 join "user" u on u.id = c.author_id
		 join game g on g.id = c.game_id
		 where `+visibleClipsSQL(media)+`
		   and (g.name ilike $1 or g.slug ilike $1 or c.game ilike $1)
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
	pool *pgxpool.Pool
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
			`insert into game (source, name, slug) values ('custom', $1, $2) returning id`, name, slug,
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
		rows = append(rows, []any{userIDs[r.IntN(len(userIDs))], title, description, snapshot, gameID, kind, status, privacy, published})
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
		`insert into game (source, name, slug) values ('custom', 'jqg game', 'jqg-game') returning id`,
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
			rows = append(rows, []any{author, c.title, c.description, c.snapshot, c.gameID, "video", "ready", "public",
				base.Add(time.Duration(100-i) * time.Hour)})
		}
	}
	// Games 12 and 13 have only clips nobody may list; 14 and 15 none.
	for i, hidden := range [][3]string{{"image", "ready", "public"}, {"video", "ready", "private"}, {"video", "processing", "public"}} {
		g := gameRows[12+i%2]
		rows = append(rows, []any{userIDs[1], "hidden", nil, g.name, g.id, hidden[0], hidden[1], hidden[2], base})
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"clip"},
		[]string{"author_id", "title", "description", "game", "game_id", "media_kind", "status", "privacy", "published_at"},
		pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}
	testutil.Exec(t, pool, `analyze`)
	gameService := games.New(games.Options{Pool: pool, Logger: logx.Discard()})
	t.Cleanup(gameService.Close)
	f.svc = New(pool, gameService, logx.Discard())
	f.pool = pool
	return f
}

// searchLocalGames is the local half of Search's games: the match
// statement, then the rows of the games shown.
func (f *searchFixture) searchLocalGames(ctx context.Context, pattern, media string, limit int) ([]games.ListItem, error) {
	counts, err := f.svc.games.ClipCounts(ctx)
	if err != nil {
		return nil, err
	}
	var local []gameCandidate
	batch := &pgx.Batch{}
	queueLocalGames(batch, counts, pattern, media, limit, &local)
	if err := f.pool.SendBatch(ctx, batch).Close(); err != nil {
		return nil, err
	}
	return f.svc.searchGames(ctx, f.pool, counts, local, nil, limit)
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

// TestSearchMatchesLegacy compares the tiered clip search and the two-part
// local game search with the single statements they replaced, on a few
// hundred random queries at several page sizes.
func TestSearchMatchesLegacy(t *testing.T) {
	ctx := context.Background()
	f := newSearchFixture(t, 7)
	r := rand.New(rand.NewPCG(11, 3))
	nonEmpty := 0
	for _, q := range f.queries(r, 300) {
		pattern := "%" + games.EscapeLike(q) + "%"
		for _, limit := range []int{1, 3, 8, 20} {
			want, err := legacySearchClips(ctx, f.svc, pattern, limit)
			testutil.NoError(t, err)
			got, err := f.svc.searchClips(ctx, f.pool, pattern, clips.MediaVideo, limit)
			testutil.NoError(t, err)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("searchClips(%q, %d) = %v, want %v", q, limit, clipIDs(got), clipIDs(want))
			}
			if len(want) > 0 {
				nonEmpty++
			}

			wantGames, err := legacySearchLocalGames(ctx, f.svc, pattern, clips.MediaVideo, limit)
			testutil.NoError(t, err)
			gotGames, err := f.searchLocalGames(ctx, pattern, clips.MediaVideo, limit)
			testutil.NoError(t, err)
			if !reflect.DeepEqual(gotGames, wantGames) {
				t.Errorf("searchLocalGames(%q, %d) = %v, want %v", q, limit, gotGames, wantGames)
			}
		}
	}
	// Guard against a fixture that tests nothing.
	if nonEmpty < 400 {
		t.Fatalf("only %d of 1200 searches found clips", nonEmpty)
	}
}

// TestSearchGamesWithManySnapshots gives the games more renamed snapshots
// than the clip counts keep. The local game search then matches snapshots
// in the clips, and must still equal the single statement it replaced.
func TestSearchGamesWithManySnapshots(t *testing.T) {
	ctx := context.Background()
	f := newSearchFixture(t, 5)
	r := rand.New(rand.NewPCG(13, 3))
	gameIDs := testutil.Value[[]string](t, f.pool, `select array_agg(id::text) from (select id from game order by slug limit 9) g`)
	authors := testutil.Value[[]string](t, f.pool, `select array_agg(id::text) from (
		(select id from "user" where disabled_at is null order by username limit 3)
		union all
		(select id from "user" where disabled_at is not null order by username limit 1)) u`)
	var rows [][]any
	for i := range 3 * 128 {
		snapshot := fmt.Sprintf("%s r%d", wordsFrom(r, nonTitleCorpus, 1), i)
		f.text = append(f.text, snapshot)
		kind, privacy := "video", "public"
		if r.IntN(4) == 0 {
			kind = "image"
		}
		if r.IntN(10) == 0 {
			privacy = "private"
		}
		rows = append(rows, []any{authors[r.IntN(len(authors))], "renamed", snapshot,
			gameIDs[r.IntN(len(gameIDs))], kind, "ready", privacy, time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)})
	}
	if _, err := f.pool.CopyFrom(ctx, pgx.Identifier{"clip"},
		[]string{"author_id", "title", "game", "game_id", "media_kind", "status", "privacy", "published_at"},
		pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}
	testutil.Exec(t, f.pool, `analyze`)
	f.svc.games.InvalidateClipCounts()
	counts, err := f.svc.games.ClipCounts(ctx)
	testutil.NoError(t, err)
	if kept, ok := counts.Renamed(); ok || len(kept) != 0 {
		t.Fatalf("the counts kept %d snapshots (ok %v), want none past the cap", len(kept), ok)
	}

	nonEmpty := 0
	for _, q := range append(f.queries(r, 120), "r1", "R12", "renamed") {
		pattern := "%" + games.EscapeLike(q) + "%"
		for _, media := range []string{clips.MediaVideo, clips.MediaImage, clips.MediaAll} {
			for _, limit := range []int{1, 8, 20} {
				want, err := legacySearchLocalGames(ctx, f.svc, pattern, media, limit)
				testutil.NoError(t, err)
				got, err := f.searchLocalGames(ctx, pattern, media, limit)
				testutil.NoError(t, err)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("searchLocalGames(%q, %s, %d) = %v, want %v", q, media, limit, got, want)
				}
				if len(want) > 0 {
					nonEmpty++
				}
			}
		}
	}
	if nonEmpty < 300 {
		t.Fatalf("only %d searches found games", nonEmpty)
	}
}

// oneConnPool hands a search its first connection and refuses the second,
// like a pool that gives up on a caller.
type oneConnPool struct {
	*pgxpool.Pool
	calls    atomic.Int32
	acquired chan struct{} // closed when the first connection is out
}

var errNoConn = errors.New("no connection")

func (p *oneConnPool) Acquire(ctx context.Context) (*pgxpool.Conn, error) {
	if p.calls.Add(1) > 1 {
		return nil, errNoConn
	}
	conn, err := p.Pool.Acquire(ctx)
	close(p.acquired)
	return conn, err
}

// TestSearchReacquireFailure: a search that gave its connection back while
// SteamGridDB answered, and cannot get another, returns that error.
func TestSearchReacquireFailure(t *testing.T) {
	ctx := context.Background()
	pool := testutil.DB(t)
	flaky := &oneConnPool{Pool: pool, acquired: make(chan struct{})}
	// SteamGridDB answers once the search holds no connection: everything
	// else is done by then, and the search is waiting for this answer.
	sgdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-flaky.acquired:
		case <-r.Context().Done():
			return
		}
		for pool.Stat().AcquiredConns() > 0 && r.Context().Err() == nil {
			time.Sleep(time.Millisecond)
		}
		fmt.Fprint(w, `{"success":true,"data":[]}`)
	}))
	t.Cleanup(sgdb.Close)
	gameService := games.New(games.Options{
		Pool:        pool,
		SteamGridDB: games.NewClient(games.ClientOptions{APIKey: "k", BaseURL: sgdb.URL}),
		Logger:      logx.Discard(),
	})
	t.Cleanup(gameService.Close)
	svc := New(flaky, gameService, logx.Discard())
	// The usual budget could run out on a slow machine before the search
	// has done its own statements, and it would then never wait.
	svc.steamGridDBBudget = time.Minute

	_, err := svc.Search(ctx, SearchOptions{
		Query: "alpha", Media: clips.MediaVideo, Limit: 8,
		WantClips: true, WantGames: true, WantUsers: true,
	})
	if calls := flaky.calls.Load(); calls != 2 {
		t.Fatalf("the search asked for a connection %d times, want 2 (err %v)", calls, err)
	}
	if !errors.Is(err, errNoConn) {
		t.Fatalf("Search: %v, want the connection error", err)
	}
	if held := pool.Stat().AcquiredConns(); held != 0 {
		t.Fatalf("%d connections still held after the search", held)
	}
}

func clipIDs(cs []clips.Clip) []string {
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.ID
	}
	return ids
}

// legacyFeedChips is the chip statement that counted clips per request,
// kept as the reference FeedChips must equal.
func legacyFeedChips(ctx context.Context, s *Service, media, viewerID string, limit int) ([]FeedChip, error) {
	listed := games.CountedClipConditions(media)
	countsCTE := `select c.game_id, count(*)::int as clip_count
		from clip c
		where c.game_id is not null and ` + listed + `
		group by c.game_id`
	args := []any{limit}
	query := `select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
			0 as interaction, k.clip_count
		from (` + countsCTE + `) k
		join game g on g.id = k.game_id
		order by k.clip_count desc, g.name, g.id
		limit $1`
	if viewerID != "" {
		args = append(args, viewerID)
		query = `with counts as (` + countsCTE + `),
			interactions as (
				select c.game_id, count(distinct v.clip_id)::int as interaction
				from clip_view v
				join clip c on c.id = v.clip_id
				where v.user_id = $2::uuid
				  and c.game_id is not null and ` + listed + `
				group by c.game_id
			)
			select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
				coalesce(i.interaction, 0)::int as interaction, k.clip_count
			from counts k
			join game g on g.id = k.game_id
			left join interactions i on i.game_id = k.game_id
			order by interaction desc, k.clip_count desc, g.name, g.id
			limit $1`
	}
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FeedChip, error) {
		var c FeedChip
		err := row.Scan(&c.ID, &c.SteamGridDBID, &c.Slug, &c.Name, &c.IconURL, &c.LogoURL, &c.Interaction, &c.ClipCount)
		return c, err
	})
}

// TestFeedChipsMatchLegacy compares the chips built on the shared counts
// with the statement that counted per request, signed out and for viewers
// with random view histories, at several page sizes.
func TestFeedChipsMatchLegacy(t *testing.T) {
	ctx := context.Background()
	f := newSearchFixture(t, 9)
	r := rand.New(rand.NewPCG(4, 2))
	ids := func(sql string) []string {
		rows, err := f.pool.Query(ctx, sql)
		testutil.NoError(t, err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		testutil.NoError(t, err)
		return out
	}
	viewers := ids(`select id::text from "user" order by username limit 6`)
	clipIDs := ids(`select id::text from clip order by id`)
	for i, viewer := range viewers {
		// The first viewer has seen nothing.
		for range i * 40 {
			testutil.Exec(t, f.pool,
				`insert into clip_view (clip_id, viewer_key, user_id) values ($1, $2, $3) on conflict do nothing`,
				clipIDs[r.IntN(len(clipIDs))], fmt.Sprintf("u:%s", viewer), viewer)
		}
	}
	for _, media := range []string{games.MediaVideo, games.MediaImage, games.MediaAll} {
		for _, viewer := range append([]string{""}, viewers...) {
			for _, limit := range []int{1, 3, 8, 40} {
				want, err := legacyFeedChips(ctx, f.svc, media, viewer, limit)
				testutil.NoError(t, err)
				got, err := f.svc.FeedChips(ctx, media, viewer, limit)
				testutil.NoError(t, err)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("FeedChips(%s, %q, %d) = %+v, want %+v", media, viewer, limit, got, want)
				}
			}
		}
	}
}
