package clips

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
	"unsafe"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/users"
)

// Request binary columns so the decoder can skip pgx's per-column
// scan plans. Each read checks the type and format against the query.
var binaryResults = pgx.QueryResultFormats{pgx.BinaryFormatCode}

// rowReader decodes columns in order and keeps the first error. Strings and
// pointers live in append-only chunks shared across rows. We size each new
// chunk from usage so far and the number of rows left in the page.
type rowReader struct {
	fields []pgconn.FieldDescription
	vals   [][]byte
	i      int
	err    error

	// expect is an initial estimate of the row count (zero when unknown);
	// rows is how many reset has started.
	expect, rows int

	arena                  strings.Builder
	arenaUsed, bytesBefore int
	strs                   slots[string]
	i32s                   slots[int32]
	i64s                   slots[int64]
	times                  slots[httpx.Time]
	games                  slots[games.Ref]
}

// A single allocation covers a typical first row, before we know the mix of
// nullable fields. Extra slots (e.g. for mentions) grow by type as needed.
type firstRow struct {
	strs  [26]string
	i32s  [9]int32
	i64s  [1]int64
	times [2]httpx.Time
	games [1]games.Ref
}

type slots[T any] struct {
	free         []T
	used, before int
}

// Each slot belongs to its result forever. Estimate the next chunk only
// when this one fills up.
func (s *slots[T]) put(r *rowReader, v T) *T {
	if len(s.free) == 0 {
		s.free = make([]T, r.chunkLen(s.before, s.used, int(unsafe.Sizeof(v))))
	}
	p := &s.free[0]
	*p = v
	s.free = s.free[1:]
	s.used++
	return p
}

// reset prepares the reader for the current row of rows.
func (r *rowReader) reset(rows pgx.CollectableRow) {
	r.fields, r.vals = rows.FieldDescriptions(), rows.RawValues()
	r.i, r.err = 0, nil
	if r.rows == 0 {
		f := new(firstRow)
		r.strs.free, r.i32s.free, r.i64s.free = f.strs[:], f.i32s[:], f.i64s[:]
		r.times.free, r.games.free = f.times[:], f.games[:]
		// Estimate the string storage once from the first row's wire size.
		size := 128
		for _, v := range r.vals {
			size += len(v)
		}
		r.arena.Grow(min(size, maxChunk))
	}
	r.rows++
	// Unbounded queries grow their estimate as more rows arrive.
	if r.rows > r.expect {
		r.expect = r.rows + r.rows/2
	}
	r.bytesBefore = r.arenaUsed + r.arena.Len()
	r.strs.before, r.i32s.before, r.i64s.before = r.strs.used, r.i32s.used, r.i64s.used
	r.times.before, r.games.before = r.times.used, r.games.used
}

// readRows keeps one reader per query, sharing allocations across its rows.
// Checking the final position catches extra columns as well as missing ones.
func readRows[T any](expect int, decode func(*rowReader) T) pgx.RowToFunc[T] {
	r := rowReader{expect: expect}
	return func(row pgx.CollectableRow) (T, error) {
		r.reset(row)
		value := decode(&r)
		return value, r.done()
	}
}

func (r *rowReader) done() error {
	if r.err == nil && r.i != len(r.vals) {
		r.failf("row has %d columns, decoded %d", len(r.vals), r.i)
	}
	return r.err
}

// Chunks are at most this many bytes unless one value needs more.
const maxChunk = 64 << 10

// Use the completed rows' average times the number of remaining rows,
// plus a little slack. A large first row can grow before any row finishes.
func (r *rowReader) chunkLen(before, initial, size int) int {
	n := initial
	if done := r.rows - 1; done > 0 {
		avg := (before + done - 1) / done
		n = avg*(r.expect-done) + avg/4 + 1
	}
	return max(1, min(n, maxChunk/size))
}

func (r *rowReader) failf(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf("decode clip column %d: %s", r.i, fmt.Sprintf(format, args...))
	}
}

// value returns the next column's bytes, nil for NULL, after checking its
// type.
func (r *rowReader) value(oid uint32) []byte {
	if r.err != nil {
		return nil
	}
	if r.i >= len(r.vals) {
		r.failf("row has only %d columns", len(r.vals))
		return nil
	}
	f := &r.fields[r.i]
	if f.DataTypeOID != oid || f.Format != pgx.BinaryFormatCode {
		r.failf("%s is type %d format %d, want type %d binary", f.Name, f.DataTypeOID, f.Format, oid)
		return nil
	}
	v := r.vals[r.i]
	r.i++
	return v
}

// notNull returns the next column's bytes, failing on NULL.
func (r *rowReader) notNull(oid uint32) []byte {
	v := r.value(oid)
	if v == nil && r.err == nil {
		r.i--
		r.failf("unexpected null")
	}
	return v
}

func (r *rowReader) str(b []byte) string {
	if r.arena.Cap()-r.arena.Len() < len(b) {
		r.arenaUsed += r.arena.Len()
		n := r.chunkLen(r.bytesBefore, r.arenaUsed, 1)
		r.arena = strings.Builder{}
		r.arena.Grow(max(n, len(b)))
	}
	return db.CopyString(&r.arena, b)
}

func (r *rowReader) text() string { return r.str(r.notNull(pgtype.TextOID)) }

func (r *rowReader) textPtr() *string { return r.optionalString(r.value(pgtype.TextOID)) }

func (r *rowReader) optionalString(v []byte) *string {
	if v == nil {
		return nil
	}
	return r.strs.put(r, r.str(v))
}

// textBytes borrows nullable text until the next row. Use str or version
// for values that outlive the row.
func (r *rowReader) textBytes() []byte { return r.value(pgtype.TextOID) }

func (r *rowReader) uuidString(v []byte) string {
	if len(v) != 16 {
		r.failf("uuid of %d bytes", len(v))
		return ""
	}
	buf := httpx.FormatUUID([16]byte(v))
	return r.str(buf[:])
}

func (r *rowReader) uuid() string { return r.uuidString(r.notNull(pgtype.UUIDOID)) }

func (r *rowReader) uuidPtr() *string {
	v := r.value(pgtype.UUIDOID)
	if v == nil {
		return nil
	}
	return r.strs.put(r, r.uuidString(v))
}

func (r *rowReader) int4Of(v []byte) int32 {
	if len(v) != 4 {
		r.failf("int4 of %d bytes", len(v))
		return 0
	}
	return int32(binary.BigEndian.Uint32(v))
}

func (r *rowReader) int4() int32 { return r.int4Of(r.notNull(pgtype.Int4OID)) }

func (r *rowReader) int4Ptr() *int32 {
	v := r.value(pgtype.Int4OID)
	if v == nil {
		return nil
	}
	return r.i32s.put(r, r.int4Of(v))
}

func (r *rowReader) int8Ptr() *int64 {
	v := r.value(pgtype.Int8OID)
	if v == nil {
		return nil
	}
	if len(v) != 8 {
		r.failf("int8 of %d bytes", len(v))
		return nil
	}
	return r.i64s.put(r, int64(binary.BigEndian.Uint64(v)))
}

func (r *rowReader) bool() bool {
	v := r.notNull(pgtype.BoolOID)
	if len(v) != 1 {
		r.failf("bool of %d bytes", len(v))
		return false
	}
	return v[0] != 0
}

func (r *rowReader) timeOf(v []byte) time.Time {
	if len(v) != 8 {
		r.failf("timestamptz of %d bytes", len(v))
		return time.Time{}
	}
	us := int64(binary.BigEndian.Uint64(v))
	if us == math.MaxInt64 || us == math.MinInt64 {
		r.failf("infinite timestamptz")
		return time.Time{}
	}
	return db.Timestamp(us).UTC()
}

func (r *rowReader) timestamptz() time.Time { return r.timeOf(r.notNull(pgtype.TimestamptzOID)) }

func (r *rowReader) timestamptzPtr() *httpx.Time {
	v := r.value(pgtype.TimestamptzOID)
	if v == nil {
		return nil
	}
	return r.times.put(r, httpx.Time(r.timeOf(v)))
}

// version is AssetVersion of a storage key, stored in the row's arena.
func (r *rowReader) version(key []byte) string {
	v := assetVersion(key)
	return r.str(v[:])
}

func (r *rowReader) versionPtr(key []byte) *string {
	if key == nil {
		return nil
	}
	return r.strs.put(r, r.version(key))
}

// gameRef reads the game columns behind the left join: id, steamgriddb_id,
// source, name, slug, release_date, hero_url, hero_blur_hash, grid_url,
// grid_blur_hash, logo_url, icon_url. A clip without a game reads all NULLs
// and gets nil.
func (r *rowReader) gameRef() *games.Ref {
	id := r.value(pgtype.UUIDOID)
	if id == nil {
		for _, oid := range [...]uint32{
			pgtype.Int4OID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TimestamptzOID,
			pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		} {
			r.value(oid)
		}
		return nil
	}
	g := r.games.put(r, games.Ref{})
	g.ID = r.uuidString(id)
	g.SteamGridDBID = r.int4Ptr()
	g.Source = r.text()
	g.Name = r.text()
	g.Slug = r.text()
	g.ReleaseDate = r.timestamptzPtr()
	g.HeroURL = r.textPtr()
	g.HeroBlurHash = blurhash.Normalize(r.textPtr())
	g.GridURL = r.textPtr()
	g.GridBlurHash = blurhash.Normalize(r.textPtr())
	g.LogoURL = r.textPtr()
	g.IconURL = r.textPtr()
	return g
}

// openArray returns the contents and length of a one-dimensional array.
// NULL and empty arrays both read as empty.
func (r *rowReader) openArray(v []byte, elemOID uint32) ([]byte, int) {
	if v == nil || r.err != nil {
		return nil, 0
	}
	if len(v) < 12 {
		r.failf("array of %d bytes", len(v))
		return nil, 0
	}
	ndim := int32(binary.BigEndian.Uint32(v))
	if oid := binary.BigEndian.Uint32(v[8:]); oid != elemOID {
		r.failf("array of type %d, want %d", oid, elemOID)
		return nil, 0
	}
	if ndim == 0 {
		return nil, 0
	}
	if ndim != 1 || len(v) < 20 {
		r.failf("array of %d dimensions", ndim)
		return nil, 0
	}
	n := int32(binary.BigEndian.Uint32(v[12:]))
	if n < 0 || int(n) > (len(v)-20)/4 {
		r.failf("array of %d elements", n)
		return nil, 0
	}
	return v[20:], int(n)
}

// Array elements and record fields use the same length prefix, -1 for NULL.
func takeField(data *[]byte) ([]byte, bool) {
	if len(*data) < 4 {
		return nil, false
	}
	n := int32(binary.BigEndian.Uint32(*data))
	p := (*data)[4:]
	if n == -1 {
		*data = p
		return nil, true
	}
	if n < 0 || int(n) > len(p) {
		return nil, false
	}
	*data = p[n:]
	return p[:n:n], true
}

// record splits a binary record into its fields, checking each type.
func (r *rowReader) record(data *[]byte, out [][]byte, oids ...uint32) {
	v, ok := takeField(data)
	if !ok || len(v) < 4 || int(binary.BigEndian.Uint32(v)) != len(out) || len(oids) != len(out) {
		r.failf("record does not have %d fields", len(out))
		return
	}
	p := v[4:]
	for i, want := range oids {
		if len(p) < 4 {
			r.failf("truncated record")
			return
		}
		if oid := binary.BigEndian.Uint32(p); oid != want {
			r.failf("record field %d of type %d, want %d", i, oid, want)
			return
		}
		p = p[4:]
		out[i], ok = takeField(&p)
		if !ok {
			r.failf("truncated record field %d", i)
			return
		}
	}
}

// textArray reads a text[] column whose elements are never NULL.
func (r *rowReader) textArray() []string {
	a, n := r.openArray(r.value(pgtype.TextArrayOID), pgtype.TextOID)
	out := make([]string, n)
	for i := range out {
		v, ok := takeField(&a)
		if !ok {
			r.failf("truncated text array")
			break
		}
		out[i] = r.str(v)
	}
	return out
}

func (r *rowReader) records() ([]byte, int) {
	return r.openArray(r.notNull(pgtype.RecordArrayOID), pgtype.RecordOID)
}

func (r *rowReader) renditions() []Rendition {
	a, n := r.records()
	out := make([]Rendition, n)
	for i := range out {
		var f [6][]byte
		r.record(&a, f[:], pgtype.TextOID, pgtype.Int4OID, pgtype.Int4OID,
			pgtype.Int4OID, pgtype.TextOID, pgtype.TextOID)
		name := r.str(f[0])
		out[i] = Rendition{
			HDR:     strings.HasSuffix(name, "-hdr"),
			Name:    name,
			Height:  r.int4Of(f[1]),
			Width:   r.int4Of(f[2]),
			FPS:     r.int4Of(f[3]),
			Version: r.version(f[4]),
			Codecs:  r.str(f[5]),
		}
	}
	return out
}

func (r *rowReader) mentions() []users.Summary {
	a, n := r.records()
	out := make([]users.Summary, n)
	for i := range out {
		var f [4][]byte
		r.record(&a, f[:], pgtype.UUIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID)
		out[i] = users.Summary{
			ID:          r.uuidString(f[0]),
			Username:    r.str(f[1]),
			DisplayName: r.optionalString(f[2]),
			Image:       r.optionalString(f[3]),
		}
	}
	return out
}
