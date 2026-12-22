package clips

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// queryRow runs sql in binary format and points a rowReader at its only
// row.
func queryRow(t *testing.T, q *pgxpool.Pool, sql string, args ...any) (*rowReader, func()) {
	t.Helper()
	rows, err := q.Query(context.Background(), sql, append([]any{binaryResults}, args...)...)
	testutil.NoError(t, err)
	if !rows.Next() {
		rows.Close()
		t.Fatalf("no row: %v", rows.Err())
	}
	r := &rowReader{}
	r.reset(rows)
	return r, rows.Close
}

// TestDecodePrimitives checks each binary decoder against pgx's own
// decoding of the same values.
func TestDecodePrimitives(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	const values = `select 'ünïcode "x" \'::text, ''::text, null::text,
		'0e19dadd-934b-44e2-b1ce-ce7374c5760e'::uuid, null::uuid,
		(-2147483648)::int4, null::int4, 9007199254740991::int8, null::int8, true, false,
		'1999-12-31 23:59:59.999999+00'::timestamptz, '2026-03-01 12:30:15.123456+00'::timestamptz,
		'1970-01-01 00:00:00+00'::timestamptz, null::timestamptz`

	type primitives struct {
		text, empty  string
		nullText     *string
		id           string
		nullID       *string
		i            int32
		nullInt      *int32
		big, nullBig *int64
		yes, no      bool
		times        [3]time.Time
		nullTime     *httpx.Time
	}
	var want primitives
	testutil.NoError(t, pool.QueryRow(ctx, values).Scan(
		&want.text, &want.empty, &want.nullText, &want.id, &want.nullID, &want.i, &want.nullInt,
		&want.big, &want.nullBig, &want.yes, &want.no, &want.times[0], &want.times[1], &want.times[2], &want.nullTime))
	for i, v := range want.times {
		want.times[i] = v.UTC()
	}

	r, done := queryRow(t, pool, values)
	defer done()
	got := primitives{
		r.text(), r.text(), r.textPtr(), r.uuid(), r.uuidPtr(), r.int4(), r.int4Ptr(),
		r.int8Ptr(), r.int8Ptr(), r.bool(), r.bool(),
		[3]time.Time{r.timestamptz(), r.timestamptz(), r.timestamptz()}, r.timestamptzPtr(),
	}
	testutil.NoError(t, r.done())
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decoded %+v, pgx returned %+v", got, want)
	}
}

func TestDecodeArraysAndRecords(t *testing.T) {
	pool := testutil.DB(t)
	r, done := queryRow(t, pool, `select array['b', 'a', '']::text[], '{}'::text[], null::text[],
		array[row('1080p'::text, 1080, 1920, 60, 'k/1080'::text, 'avc1'::text),
			row('720p'::text, 720, 1280, 30, 'k/720'::text, 'hev1'::text)],
		array[]::record[],
		array[row('0e19dadd-934b-44e2-b1ce-ce7374c5760e'::uuid, 'zed'::text, null::text, '/i.png'::text)]`)
	defer done()
	if got := r.textArray(); !reflect.DeepEqual(got, []string{"b", "a", ""}) {
		t.Errorf("text[] = %q", got)
	}
	if got := r.textArray(); got == nil || len(got) != 0 {
		t.Errorf("empty text[] = %#v", got)
	}
	if got := r.textArray(); got == nil || len(got) != 0 {
		t.Errorf("null text[] = %#v", got)
	}
	want := []Rendition{
		{Name: "1080p", Height: 1080, Width: 1920, FPS: 60, Codecs: "avc1", Version: AssetVersion("k/1080")},
		{Name: "720p", Height: 720, Width: 1280, FPS: 30, Codecs: "hev1", Version: AssetVersion("k/720")},
	}
	if got := r.renditions(); !reflect.DeepEqual(got, want) {
		t.Errorf("renditions = %+v", got)
	}
	if got := r.renditions(); got == nil || len(got) != 0 {
		t.Errorf("no renditions = %#v", got)
	}
	mentions := r.mentions()
	if len(mentions) != 1 || mentions[0].ID != "0e19dadd-934b-44e2-b1ce-ce7374c5760e" || mentions[0].Username != "zed" ||
		mentions[0].DisplayName != nil || mentions[0].Image == nil || *mentions[0].Image != "/i.png" {
		t.Errorf("mentions = %+v", mentions)
	}
	testutil.NoError(t, r.done())
}

// TestDecodeRejectsDrift checks that a column list out of step with the
// decoder fails instead of being misread.
func TestDecodeRejectsDrift(t *testing.T) {
	pool := testutil.DB(t)
	for _, tc := range []struct{ name, sql, want string }{
		{"wrong type", `select 'video'::text, 42::int4`, "want type 2950"},
		{"unexpected null", `select null::text`, "unexpected null"},
		{"too few columns", `select 'video'::text`, "only 1 columns"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, done := queryRow(t, pool, tc.sql)
			defer done()
			decodeClip(r, false)
			err := r.done()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("wrong record field type", func(t *testing.T) {
		r, done := queryRow(t, pool, `select array[row('720p'::text, 720, 1280, 60, 'key'::text, 1::int4)]`)
		defer done()
		r.renditions()
		if r.err == nil || !strings.Contains(r.err.Error(), "record field 5") {
			t.Fatalf("err = %v, want a codec type error", r.err)
		}
	})

	// A full clip row followed by a column the decoder does not expect.
	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "drift"})
	id := insertClip(t, pool, seedClip{Author: author.ID, Title: "x"})
	r, done := queryRow(t, pool, `select `+clipColumns+`, 1::int4 `+clipFrom+` where c.id = $1`, id)
	defer done()
	decodeClip(r, false)
	if err := r.done(); err == nil || !strings.Contains(err.Error(), "decoded") {
		t.Fatalf("err = %v, want a column count error", err)
	}
}
