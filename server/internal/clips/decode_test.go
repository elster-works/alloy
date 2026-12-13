package clips

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/testutil"
)

// queryRow runs sql in binary format and points a rowReader at its only
// row.
func queryRow(t *testing.T, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, sql string, args ...any) (*rowReader, func()) {
	t.Helper()
	rows, err := q.Query(context.Background(), sql, append([]any{binaryResults}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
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

	var want struct {
		s1, s2     string
		s3         *string
		u1         string
		u2         *string
		i1         int32
		i2         *int32
		i3         *int64
		i4         *int64
		b1, b2     bool
		t1, t2, t3 time.Time
		t4         *time.Time
	}
	if err := pool.QueryRow(ctx, strings.Replace(values, "'::uuid, null::uuid", "'::uuid::text, null::uuid::text", 1)).Scan(
		&want.s1, &want.s2, &want.s3, &want.u1, &want.u2, &want.i1, &want.i2, &want.i3, &want.i4,
		&want.b1, &want.b2, &want.t1, &want.t2, &want.t3, &want.t4); err != nil {
		t.Fatal(err)
	}

	r, done := queryRow(t, pool, values)
	defer done()
	if got := r.text(); got != want.s1 {
		t.Errorf("text = %q, want %q", got, want.s1)
	}
	if got := r.text(); got != want.s2 {
		t.Errorf("empty text = %q", got)
	}
	if got := r.textPtr(); got != nil {
		t.Errorf("null text = %q", *got)
	}
	if got := r.uuid(); got != want.u1 {
		t.Errorf("uuid = %q, want %q", got, want.u1)
	}
	if got := r.uuidPtr(); got != nil {
		t.Errorf("null uuid = %q", *got)
	}
	if got := r.int4(); got != want.i1 {
		t.Errorf("int4 = %d, want %d", got, want.i1)
	}
	if got := r.int4Ptr(); got != nil {
		t.Errorf("null int4 = %d", *got)
	}
	if got := r.int8Ptr(); got == nil || *got != *want.i3 {
		t.Errorf("int8 = %v, want %d", got, *want.i3)
	}
	if got := r.int8Ptr(); got != nil {
		t.Errorf("null int8 = %d", *got)
	}
	if r.bool() != true || r.bool() != false {
		t.Error("bool mismatch")
	}
	for _, w := range []time.Time{want.t1, want.t2, want.t3} {
		got := r.timestamptz()
		if !got.Equal(w) || got.Location() != time.UTC {
			t.Errorf("timestamptz = %v, want %v in UTC", got, w)
		}
	}
	if got := r.timestamptzPtr(); got != nil {
		t.Errorf("null timestamptz = %v", got)
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.i != len(r.vals) {
		t.Errorf("decoded %d of %d columns", r.i, len(r.vals))
	}
}

func TestDecodeArraysAndRecords(t *testing.T) {
	pool := testutil.DB(t)
	r, done := queryRow(t, pool, `select array['b', 'a', '']::text[], '{}'::text[], null::text[],
		row(array['1080p', '720p'], array[false, true], array[1080, 720], array[1920, 1280],
			array[60, 30], array['k/1080', 'k/720'], array['avc1', 'hev1']),
		row(null::text[], null::bool[], null::int4[], null::int4[], null::int4[], null::text[], null::text[]),
		row(array['0e19dadd-934b-44e2-b1ce-ce7374c5760e'::uuid], array['zed'], array[null::text], array['/i.png'])`)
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
		{Name: "1080p", Height: 1080, Width: 1920, FPS: 60, Codecs: "avc1", Version: AssetVersion("k/1080"), key: "k/1080"},
		{Name: "720p", Height: 720, Width: 1280, FPS: 30, Codecs: "hev1", Version: AssetVersion("k/720"), key: "k/720", og: true},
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
	if r.err != nil {
		t.Fatal(r.err)
	}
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
			_, err := decodeClip(r, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}

	// A full clip row followed by a column the decoder does not expect.
	author := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "drift"})
	id := insertClip(t, pool, seedClip{Author: author.ID, Title: "x"})
	r, done := queryRow(t, pool, `select `+clipColumns+`, 1::int4 `+clipFrom+` where c.id = $1`, id)
	defer done()
	if _, err := decodeClip(r, false); err == nil || !strings.Contains(err.Error(), "decoded") {
		t.Fatalf("err = %v, want a column count error", err)
	}
}
