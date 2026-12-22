package clips

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// seedBulk generates clips public ready video clips spread over 50 authors
// and 20 games, each with three renditions, two tags and a thumbnail.
func seedBulk(tb testing.TB, pool *pgxpool.Pool, clips int) {
	tb.Helper()
	stmts := []string{
		`insert into "user" (username, display_name, image)
		 select 'bulk' || i, 'Bulk ' || i, '/api/v1/assets/users/' || i || '.png'
		 from generate_series(1, 50) i`,
		`insert into game (steamgriddb_id, name, slug, hero_url, grid_url)
		 select i, 'Game ' || i, 'game-' || i, 'https://cdn.example/h' || i, 'https://cdn.example/g' || i
		 from generate_series(1, 20) i`,
		`insert into clip (author_id, title, description, game_id, game, privacy, status, media_kind,
			source_key, source_content_type, source_codecs, source_size_bytes, duration_ms, width, height,
			thumb_key, thumb_blur_hash, view_count, published_at, created_at)
		 select (select id from "user" where username = 'bulk' || (1 + i % 50)),
			'clip ' || i, 'description ' || i,
			(select id from game where slug = 'game-' || (1 + i % 20)), 'Game ' || (1 + i % 20),
			'public', 'ready', 'video', 'clips/' || i || '/source.mp4', 'video/mp4',
			'avc1.640028,mp4a.40.2', 100000000, 30000, 1920, 1080,
			'thumbs/' || i || '.jpg', 'LEHV6nWB2yk8pyo0adR*.7kCMdnj', (i * 7919) % 1000,
			now() - (i || ' minutes')::interval, now() - (i || ' minutes')::interval
		 from generate_series(1, $1::int) i`,
		`insert into clip_rendition (clip_id, name, is_og, height, width, fps, storage_key, codecs, size_bytes)
		 select c.id, r.name, r.og, r.h, r.w, r.fps, 'renditions/' || c.id || '/' || r.name, 'avc1.640028,mp4a.40.2', 1000
		 from clip c cross join (values ('1080p60', false, 1080, 1920, 60), ('720p', true, 720, 1280, 30),
			('480p', false, 480, 854, 30)) r(name, og, h, w, fps)`,
		`insert into clip_tag (clip_id, tag) select c.id, t from clip c cross join (values ('ace'), ('ranked')) v(t)`,
		`analyze`,
	}
	for _, stmt := range stmts {
		var args []any
		if strings.Contains(stmt, "$1") {
			args = append(args, clips)
		}
		testutil.Exec(tb, pool, stmt, args...)
	}
}

// BenchmarkListPage24 loads one 24-clip page of the public feed (top sort,
// second page via a cursor) out of 3000 clips with renditions and tags.
func BenchmarkListPage24(b *testing.B) {
	pool := testutil.DB(b)
	seedBulk(b, pool, 3000)
	store := NewStore(pool)
	ctx := context.Background()
	var w Where
	PublicListing(&w, MediaVideo)
	first, err := store.ListPage(ctx, w, SortTop, "", 24)
	if err != nil || first.NextCursor == nil {
		b.Fatal(err)
	}
	cursor := *first.NextCursor

	for _, sortMode := range []Sort{SortTop, SortRecent} {
		b.Run(string(sortMode), func(b *testing.B) {
			raw := ""
			if sortMode == SortTop {
				raw = cursor
			}
			b.ReportAllocs()
			for b.Loop() {
				page, err := store.ListPage(ctx, w, sortMode, raw, 24)
				if err != nil || len(page.Items) != 24 {
					b.Fatal(err)
				}
			}
		})
	}
}
