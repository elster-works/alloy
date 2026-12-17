package profiles

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// statementCounter counts the statements a pool sends, and the round trips:
// a batch sends its statements in one.
type statementCounter struct{ n, trips atomic.Int64 }

func (c *statementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	c.trips.Add(1)
	return ctx
}

func (c *statementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (c *statementCounter) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	c.trips.Add(1)
	return ctx
}

func (c *statementCounter) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {
	c.n.Add(1)
}

func (c *statementCounter) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

// TestStatementsPerRead pins how many SQL statements each read costs, so a
// later change cannot quietly add a per-row query or a separate lookup.
func TestStatementsPerRead(t *testing.T) {
	ctx := context.Background()
	url := testutil.DatabaseURL(t)
	cfg, err := pgxpool.ParseConfig(url)
	testutil.NoError(t, err)
	counter := &statementCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	testutil.NoError(t, err)
	t.Cleanup(pool.Close)
	plain, err := db.Open(ctx, url, 2)
	testutil.NoError(t, err)
	t.Cleanup(plain.Close)

	sgdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":[{"id":101,"name":"Alpha"}]}`)
	}))
	t.Cleanup(sgdb.Close)
	gameService := games.New(games.Options{
		Pool:        pool,
		SteamGridDB: games.NewClient(games.ClientOptions{APIKey: "k", BaseURL: sgdb.URL}),
		Logger:      logx.Discard(),
	})
	t.Cleanup(gameService.Close)
	svc := New(pool, gameService, logx.Discard())

	author := testutil.CreateUser(t, plain, testutil.UserOptions{Username: "author"})
	viewer := testutil.CreateUser(t, plain, testutil.UserOptions{Username: "viewer"})
	testutil.CreateUser(t, plain, testutil.UserOptions{Username: "empty"})
	var gameID string
	testutil.NoError(t, plain.QueryRow(ctx,
		`insert into game (steamgriddb_id, name, slug, refresh_after) values (101, 'Alpha', 'alpha', now() + interval '1 day') returning id`,
	).Scan(&gameID))
	for i := range 3 {
		var clipID string
		testutil.NoError(t, plain.QueryRow(ctx,
			`insert into clip (author_id, title, status, privacy, game_id, published_at, source_key)
			 values ($1, $2, 'ready', 'public', $3, now() - make_interval(hours => $4), 'k')
			 returning id`, author.ID, fmt.Sprintf("alpha clip %d", i), gameID, i+1,
		).Scan(&clipID))
		testutil.Exec(t, plain, `insert into clip_tag (clip_id, tag) values ($1, 'ace')`, clipID)
		testutil.Exec(t, plain,
			`insert into clip_view (clip_id, viewer_key, user_id) values ($1, 'v', $2)`, clipID, viewer.ID)
	}

	cases := []struct {
		name string
		want int64
		run  func() (int, error)
	}{
		// The games directory, chips, game page and search share one
		// aggregate per process, counted on first use.
		{"clip counts", 1, func() (int, error) {
			c, err := gameService.ClipCounts(ctx)
			if err != nil {
				return 0, err
			}
			return c.Game(gameID, games.MediaVideo), nil
		}},
		{"feed recent", 1, func() (int, error) {
			p, err := svc.Feed(ctx, FeedOptions{Media: "video", Sort: "recent", Limit: 2})
			return len(p.Items), err
		}},
		{"feed chips", 1, func() (int, error) {
			c, err := svc.FeedChips(ctx, "video", viewer.ID, 20)
			return len(c), err
		}},
		{"tag suggestions", 1, func() (int, error) {
			s, err := svc.TagSuggestions(ctx, "a", clips.MediaVideo)
			return len(s), err
		}},
		{"tag clips", 1, func() (int, error) {
			p, err := svc.TagClips(ctx, "ace", "", clips.MediaVideo, clips.SortTop, "", 50)
			return len(p.Items), err
		}},
		{"tag games", 1, func() (int, error) {
			g, err := svc.TagGames(ctx, "ace", clips.MediaVideo)
			return len(g.Items), err
		}},
		// Clips (here all four ranks, as three title hits leave the page of
		// eight short; the title rank reads whole clips, and the later ranks
		// found nothing to load), users and local game matches in one
		// batch, then the rows of local and SteamGridDB games together.
		{"search", 7, func() (int, error) {
			r, err := svc.Search(ctx, SearchOptions{
				Query: "alpha", Media: clips.MediaVideo, Limit: 8,
				WantClips: true, WantGames: true, WantUsers: true,
			})
			if err != nil {
				return 0, err
			}
			return len(r.Clips) + len(r.Games), nil
		}},
		{"profile", 1, func() (int, error) {
			_, err := svc.Profile(ctx, "AUTHOR")
			return 1, err
		}},
		{"relationship", 1, func() (int, error) {
			r, err := svc.Relationship(ctx, "author", &viewer)
			if err == nil && r.Counts != nil {
				return 0, fmt.Errorf("counts for a stranger")
			}
			return 1, err
		}},
		{"user clips", 1, func() (int, error) {
			p, err := svc.ListUserClips(ctx, "author", nil, ClipListOptions{Tab: TabAll, Media: "all", Sort: "recent", Limit: 2})
			return len(p.Items), err
		}},
		// An empty page needs the lookup that tells "no such user" apart.
		{"user clips, empty", 2, func() (int, error) {
			_, err := svc.ListUserClips(ctx, "empty", nil, ClipListOptions{Tab: TabTagged, Media: "all", Sort: "recent", Limit: 2})
			return 1, err
		}},
		{"user games", 2, func() (int, error) {
			p, err := svc.ListUserGames(ctx, "author", nil, "", 10)
			return len(p.Items), err
		}},
		{"list users", 1, func() (int, error) {
			u, err := svc.ListUsers(ctx, "o", 8, viewer.ID)
			return len(u), err
		}},
	}
	for _, tc := range cases {
		counter.n.Store(0)
		counter.trips.Store(0)
		got, err := tc.run()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got == 0 {
			t.Fatalf("%s: returned nothing; the fixture should make it", tc.name)
		}
		if n := counter.n.Load(); n != tc.want {
			t.Errorf("%s: %d statements, want %d", tc.name, n, tc.want)
		}
		if tc.name == "search" {
			if trips := counter.trips.Load(); trips != 6 {
				t.Errorf("search: %d round trips, want 6", trips)
			}
		}
	}
}
