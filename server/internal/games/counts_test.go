package games

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/testutil"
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
