package games

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

// legacyListGames is the games directory query before the counts stopped
// joining "user", kept as the reference ListGames must equal.
const legacyListGames = `with counts as (
		select c.game_id, count(*)::int as clip_count
		from clip c
		join "user" u on u.id = c.author_id
		where %s
		group by c.game_id
	 )
	 select ` + RefColumns + `, k.clip_count
	 from counts k
	 left join game g on g.id = k.game_id
	 order by (k.game_id is not null), k.clip_count desc, g.name asc, g.id asc
	 offset $1 limit $2`

// TestCountsMatchLegacy compares ListGames and GameDetail, whose counts
// test the author with an anti-join, with the joined queries they replaced,
// on random clips in every visibility state by enabled and disabled
// authors, with and without a game.
func TestCountsMatchLegacy(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	r := rand.New(rand.NewPCG(5, 8))

	var users []string
	for i := range 12 {
		var disabled *time.Time
		if i%4 == 0 {
			now := time.Now()
			disabled = &now
		}
		id := testutil.Value[string](t, env.pool, `insert into "user" (username, disabled_at) values ($1, $2) returning id`,
			fmt.Sprintf("u%d", i), disabled)
		users = append(users, id)
	}
	var gameIDs []string
	var slugs []string
	for i := range 10 {
		slug := fmt.Sprintf("g-%d", i)
		gameIDs = append(gameIDs, insertGame(t, env.pool, fmt.Sprintf("Game %d", i%6), slug, nil))
		slugs = append(slugs, slug)
	}
	var rows [][]any
	for range 400 {
		var gameID any
		if r.IntN(5) != 0 {
			gameID = gameIDs[r.IntN(8)] // the last two games get no clips
		}
		rows = append(rows, []any{
			users[r.IntN(len(users))], "clip", gameID,
			[]string{"video", "image"}[r.IntN(2)],
			[]string{"ready", "ready", "ready", "pending", "failed"}[r.IntN(5)],
			[]string{"public", "public", "public", "unlisted", "private"}[r.IntN(5)],
		})
	}
	if _, err := env.pool.CopyFrom(ctx, pgx.Identifier{"clip"},
		[]string{"author_id", "title", "game_id", "media_kind", "status", "privacy"}, pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}

	for _, media := range []string{MediaAll, MediaVideo, MediaImage} {
		listed := `c.status = 'ready' and c.privacy = 'public' and u.disabled_at is null`
		if media != MediaAll {
			listed += ` and c.media_kind = '` + media + `'`
		}
		for _, page := range [][2]int{{0, 3}, {2, 4}, {0, 100}} {
			got, _, err := env.svc.ListGames(ctx, media, page[0], page[1])
			testutil.NoError(t, err)
			legacy, err := env.pool.Query(ctx, fmt.Sprintf(legacyListGames, listed), page[0], page[1]+1)
			testutil.NoError(t, err)
			want, err := pgx.CollectRows(legacy, ScanListItem)
			testutil.NoError(t, err)
			want = want[:min(len(want), page[1])]
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ListGames(%s, %v) = %+v, want %+v", media, page, got, want)
			}
		}

		for _, slug := range append(slugs, UncategorisedSlug) {
			item, err := env.svc.GameDetail(ctx, slug, media)
			testutil.NoError(t, err)
			cond := "c.game_id = (select id from game where slug = $1)"
			args := []any{slug}
			if slug == UncategorisedSlug {
				cond, args = "c.game_id is null", nil
			}
			var want int
			testutil.NoError(t, env.pool.QueryRow(ctx, `select count(*)::int from clip c join "user" u on u.id = c.author_id
				where `+cond+` and `+listed, args...).Scan(&want))
			if item == nil || item.ClipCount != want {
				t.Errorf("GameDetail(%s, %s) = %+v, want count %d", slug, media, item, want)
			}
		}
	}
}

// aggregateCounter counts the ClipCounts aggregates a pool runs.
type aggregateCounter struct{ n atomic.Int32 }

func (c *aggregateCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "group by c.game_id, c.game, c.media_kind") {
		c.n.Add(1)
	}
	return ctx
}

func (c *aggregateCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestClipCountsCache covers the life of the shared aggregate: reused until
// it ages out or is invalidated, one aggregate for concurrent misses, and
// game rows always read now.
func TestClipCountsCache(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(testutil.DatabaseURL(t))
	testutil.NoError(t, err)
	counter := &aggregateCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	testutil.NoError(t, err)
	t.Cleanup(pool.Close)
	clock := &testClock{now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	svc := New(Options{Pool: pool, Logger: logx.Discard(), Now: clock.Now})
	t.Cleanup(svc.Close)

	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "uploader"})
	alpha := insertGame(t, pool, "Alpha", "alpha", nil)
	beta := insertGame(t, pool, "Beta", "beta", nil)
	clips(t, pool, 2, clipSpec{author: author.ID, game: alpha})
	clips(t, pool, 1, clipSpec{author: author.ID, game: beta})
	clips(t, pool, 1, clipSpec{author: author.ID, game: beta, kind: MediaImage})

	directory := func(media string) string {
		t.Helper()
		items, _, err := svc.ListGames(ctx, media, 0, 10)
		testutil.NoError(t, err)
		var parts []string
		for _, item := range items {
			parts = append(parts, fmt.Sprintf("%s:%d", item.Name, item.ClipCount))
		}
		return strings.Join(parts, " ")
	}
	expect := func(media, want string, aggregates int32) {
		t.Helper()
		if got := directory(media); got != want {
			t.Errorf("ListGames(%s) = %q, want %q", media, got, want)
		}
		if n := counter.n.Load(); n != aggregates {
			t.Errorf("%d aggregates so far, want %d", n, aggregates)
		}
	}

	// One aggregate serves every media kind.
	expect(MediaVideo, "Alpha:2 Beta:1", 1)
	expect(MediaAll, "Alpha:2 Beta:2", 1)
	expect(MediaImage, "Beta:1", 1)

	// A clip written elsewhere shows once the counts age out.
	clips(t, pool, 2, clipSpec{author: author.ID, game: beta})
	expect(MediaVideo, "Alpha:2 Beta:1", 1)
	clock.Advance(ClipCountsMaxAge - time.Second)
	expect(MediaVideo, "Alpha:2 Beta:1", 1)
	clock.Advance(time.Second)
	expect(MediaVideo, "Beta:3 Alpha:2", 2)

	// A write in this process shows at once.
	clips(t, pool, 1, clipSpec{author: author.ID})
	svc.InvalidateClipCounts()
	expect(MediaVideo, "Uncategorised:1 Beta:3 Alpha:2", 3)

	// Game rows are read now: a rename or deletion elsewhere shows before
	// the counts are recounted.
	testutil.Exec(t, pool, `update game set name = 'Alpha Prime' where id = $1`, alpha)
	testutil.Exec(t, pool, `delete from game where id = $1`, beta)
	expect(MediaVideo, "Uncategorised:1 Alpha Prime:2", 3)
	if item, err := svc.GameDetail(ctx, "beta", MediaVideo); err != nil || item != nil {
		t.Errorf("GameDetail(deleted) = %+v, %v", item, err)
	}
	svc.InvalidateClipCounts()
	expect(MediaVideo, "Uncategorised:4 Alpha Prime:2", 4)

	// An admin change invalidates in process.
	_, err = svc.Update(ctx, alpha, UpdateInput{Name: new("Alpha Zero")})
	testutil.NoError(t, err)
	expect(MediaVideo, "Uncategorised:4 Alpha Zero:2", 5)

	// Concurrent misses share one aggregate.
	svc.InvalidateClipCounts()
	results := testutil.Concurrent(32, func(int) *ClipCounts {
		c, err := svc.ClipCounts(ctx)
		testutil.NoError(t, err)
		return c
	})
	for _, c := range results[1:] {
		if c != results[0] {
			t.Fatal("concurrent misses got different snapshots")
		}
	}
	if n := counter.n.Load(); n != 6 {
		t.Errorf("%d aggregates after concurrent misses, want 6", n)
	}
}

// TestClipCountsInvalidatedDuringBuild checks that an aggregate started
// before an invalidation is not kept: the write it may have missed shows on
// the next read.
func TestClipCountsInvalidatedDuringBuild(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	author := testutil.CreateUser(t, env.pool, testutil.UserOptions{Username: "uploader"})
	game := insertGame(t, env.pool, "Alpha", "alpha", nil)
	clips(t, env.pool, 1, clipSpec{author: author.ID, game: game})

	c := &env.svc.counts
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	stale, err := env.svc.countClips(ctx, gen)
	testutil.NoError(t, err)
	clips(t, env.pool, 1, clipSpec{author: author.ID, game: game})
	env.svc.InvalidateClipCounts()
	// The build that started before the invalidation finishes now.
	c.mu.Lock()
	if c.gen == stale.gen {
		c.cur = stale
	}
	c.mu.Unlock()

	counts, err := env.svc.ClipCounts(ctx)
	testutil.NoError(t, err)
	if n := counts.Game(game, MediaVideo); n != 2 {
		t.Fatalf("count after invalidation = %d, want 2", n)
	}
}
