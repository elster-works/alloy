package clips

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/httpx"
)

// The read-path benchmarks below run the listings the HTTP benchmark
// (server/bench) measures, against its seeded database, and encode each
// result the way httpx.JSON does, so -benchmem shows the allocations of one
// request's domain and encoding work. Point ALLOY_BENCH_DATABASE_URL at a
// database seeded by `go run ./bench seed` (or left behind by a
// `bench/run.sh go` run, e.g. alloy_bench_go); without it they skip.
//
//	ALLOY_BENCH_DATABASE_URL='postgres://...alloy_bench_go?host=...' \
//	  go test -run '^$' -bench 'Read' -benchmem ./internal/clips/

type readBench struct {
	pool     *pgxpool.Pool
	store    *Store
	tag      string
	username string
	clipID   string
}

func openReadBench(b *testing.B) *readBench {
	dsn := os.Getenv("ALLOY_BENCH_DATABASE_URL")
	if dsn == "" {
		b.Skip("ALLOY_BENCH_DATABASE_URL not set")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		b.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	rb := &readBench{pool: pool, store: NewStore(pool)}
	// The most used tag, a prolific author, and a ready public clip.
	err = pool.QueryRow(ctx, `select tag from clip_tag group by tag order by count(*) desc, tag limit 1`).Scan(&rb.tag)
	if err == nil {
		err = pool.QueryRow(ctx, `select u.username from clip c join "user" u on u.id = c.author_id
			where c.status = 'ready' and c.privacy = 'public'
			group by u.username order by count(*) desc, u.username limit 1`).Scan(&rb.username)
	}
	if err == nil {
		err = pool.QueryRow(ctx, `select id::text from clip where status = 'ready' and privacy = 'public'
			and media_kind = 'video' order by view_count desc, id limit 1`).Scan(&rb.clipID)
	}
	if err != nil {
		b.Fatal(err)
	}
	return rb
}

// encodeLike encodes v the way httpx.JSON does, into a reused buffer.
func encodeLike(b *testing.B, buf *[]byte, v any) {
	out, err := httpx.AppendJSONValue((*buf)[:0], v)
	if err != nil {
		b.Fatal(err)
	}
	*buf = append(out, '\n')
}

// encodeReflect is how httpx.JSON encoded before clips encoded themselves.
func encodeReflect(b *testing.B, buf *bytes.Buffer, v any) {
	buf.Reset()
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		b.Fatal(err)
	}
}

func benchPage(b *testing.B, load func() (httpx.Page[Clip], error)) {
	page, err := load()
	if err != nil {
		b.Fatal(err)
	}
	if len(page.Items) == 0 {
		b.Fatal("empty page")
	}
	var buf []byte
	var reflected bytes.Buffer
	b.Run("query", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := load(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeLike(b, &buf, page)
		}
		b.SetBytes(int64(len(buf)))
	})
	b.Run("encode_reflect", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeReflect(b, &reflected, page)
		}
		b.SetBytes(int64(reflected.Len()))
	})
	b.Run("total", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			page, err := load()
			if err != nil {
				b.Fatal(err)
			}
			encodeLike(b, &buf, page)
		}
	})
}

func BenchmarkReadFeed(b *testing.B) {
	rb := openReadBench(b)
	ctx := context.Background()
	var w Where
	PublicListing(&w, MediaVideo)
	for _, sort := range []Sort{SortRecent, SortTop} {
		b.Run(string(sort), func(b *testing.B) {
			benchPage(b, func() (httpx.Page[Clip], error) { return rb.store.ListPage(ctx, w, sort, "", 24) })
		})
	}
}

func BenchmarkReadTag(b *testing.B) {
	rb := openReadBench(b)
	ctx := context.Background()
	// listTagClips: public videos with the tag, top sort, default limit 50.
	var w Where
	PublicListing(&w, MediaVideo)
	HasTag(&w, rb.tag)
	benchPage(b, func() (httpx.Page[Clip], error) { return rb.store.ListPage(ctx, w, SortTop, "", 50) })
}

func BenchmarkReadProfile(b *testing.B) {
	rb := openReadBench(b)
	ctx := context.Background()
	// listUserClips as an anonymous viewer, default media and sort
	// (profiles.ListUserClips builds the same conditions).
	var w Where
	target := `(select tu.id from "user" tu where lower(tu.username) = lower(` + w.Arg(rb.username) +
		`) and tu.disabled_at is null)`
	w.And("c.author_id = " + target)
	w.And("c.status = 'ready'")
	w.And("c.privacy = 'public'")
	w.And("u.disabled_at is null")
	MediaKind(&w, MediaAll)
	benchPage(b, func() (httpx.Page[Clip], error) {
		return rb.store.ListProfilePage(ctx, w, ProfileSortRecent, "", 24)
	})
}

func BenchmarkReadDetail(b *testing.B) {
	rb := openReadBench(b)
	ctx := context.Background()
	load := func() *Clip {
		c, _, err := rb.store.Get(ctx, rb.clipID, nil, PolicyMetadata)
		if err != nil {
			b.Fatal(err)
		}
		return c
	}
	c := load()
	var buf []byte
	var reflected bytes.Buffer
	b.Run("query", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			load()
		}
	})
	b.Run("encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeLike(b, &buf, c)
		}
	})
	b.Run("encode_reflect", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeReflect(b, &reflected, c)
		}
	})
	b.Run("total", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeLike(b, &buf, load())
		}
	})
}
