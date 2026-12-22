package clips

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/users"
)

// fillMode says how valueFiller sets optional parts of a value.
type fillMode int

const (
	fillFull        fillMode = iota // every pointer set, every slice two long
	fillEmpty                       // every pointer nil, every slice nil
	fillEmptyLists                  // every pointer set, every slice empty but not nil
	fillRandom                      // each choice random
	fillRandomShort                 // random, but short ASCII strings
)

// awkwardStrings exercise the escaping rules (written with \x so the
// source stays ASCII): quotes, backslashes, HTML characters, control
// characters, U+2028/U+2029, multi-byte text, and invalid UTF-8.
var awkwardStrings = []string{
	"", "plain", `quote " backslash \ slash /`, "<script>&</script>", "\x00\x01\x1f\x7f",
	"\b\f\n\r\t", "line\xe2\x80\xa8sep\xe2\x80\xa9para", "\xc3\xa9 \xe6\x97\xa5\xe6\x9c\xac \xf0\x9f\x8e\xae",
	"\xff", "a\xc3", "\xed\xa0\x80", "\xf4\x90\x80\x80", "cut \xe2\x80", "\xef\xbf\xbd",
}

// valueFiller sets every exported field of a value by reflection, so a field
// added to a wire type is populated without the test knowing about it.
type valueFiller struct {
	t    *testing.T
	mode fillMode
	rng  *rand.Rand
}

var timeType = reflect.TypeFor[httpx.Time]()

func (f *valueFiller) chance() bool {
	switch f.mode {
	case fillFull, fillEmptyLists:
		return true
	case fillEmpty:
		return false
	}
	return f.rng.IntN(2) == 0
}

func (f *valueFiller) str() string {
	switch f.mode {
	case fillFull, fillEmptyLists:
		return awkwardStrings[2+f.rng.IntN(len(awkwardStrings)-2)]
	case fillEmpty:
		return ""
	case fillRandomShort:
		return "s" + string(rune('a'+f.rng.IntN(26)))
	}
	switch f.rng.IntN(3) {
	case 0:
		return awkwardStrings[f.rng.IntN(len(awkwardStrings))]
	case 1:
		// Random bytes, mostly invalid UTF-8.
		b := make([]byte, f.rng.IntN(12))
		for i := range b {
			b[i] = byte(f.rng.Uint32())
		}
		return string(b)
	}
	// Random runes across the planes, U+2028 and U+2029 among them.
	rs := make([]rune, f.rng.IntN(8))
	for i := range rs {
		switch f.rng.IntN(4) {
		case 0:
			rs[i] = rune(f.rng.IntN(0x80))
		case 1:
			rs[i] = 0x2027 + rune(f.rng.IntN(4))
		default:
			rs[i] = rune(f.rng.IntN(0x110000))
		}
	}
	return string(rs)
}

func (f *valueFiller) fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(f.str())
	case reflect.Bool:
		v.SetBool(f.mode != fillEmpty && (f.mode != fillRandom || f.rng.IntN(2) == 0))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if f.mode == fillEmpty {
			v.SetInt(0)
			return
		}
		bits := v.Type().Bits()
		switch f.rng.IntN(4) {
		case 0:
			v.SetInt(-1 << (bits - 1))
		case 1:
			v.SetInt(1<<(bits-1) - 1)
		default:
			v.SetInt(f.rng.Int64() >> (64 - bits))
		}
	case reflect.Float32, reflect.Float64:
		if f.mode != fillEmpty {
			v.SetFloat(f.rng.NormFloat64() * math.Pow(10, float64(f.rng.IntN(40)-20)))
		}
	case reflect.Pointer:
		if !f.chance() {
			v.SetZero()
			return
		}
		p := reflect.New(v.Type().Elem())
		f.fill(p.Elem())
		v.Set(p)
	case reflect.Slice:
		var n int
		switch f.mode {
		case fillFull:
			n = 2
		case fillEmpty:
			v.SetZero()
			return
		case fillEmptyLists:
			n = 0
		default:
			if f.rng.IntN(4) == 0 {
				v.SetZero()
				return
			}
			n = f.rng.IntN(4)
		}
		s := reflect.MakeSlice(v.Type(), n, n)
		for i := range n {
			f.fill(s.Index(i))
		}
		v.Set(s)
	case reflect.Struct:
		if v.Type() == timeType {
			var tm time.Time
			if f.mode != fillEmpty {
				// Anywhere from before year 1 to after 9999, any zone.
				sec := f.rng.Int64N(400000*365*86400) - 100000*365*86400
				tm = time.Unix(sec, f.rng.Int64N(1e9)).In(time.FixedZone("z", (f.rng.IntN(48)-24)*1800))
			}
			v.Set(reflect.ValueOf(httpx.Time(tm)))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				f.fill(v.Field(i))
			}
		}
	default:
		f.t.Fatalf("valueFiller cannot fill a %s (%s); teach it, and check the clip encoder handles it", v.Kind(), v.Type())
	}
}

func (f *valueFiller) clip() Clip {
	var c Clip
	f.fill(reflect.ValueOf(&c).Elem())
	return c
}

// reflectJSON is what httpx.JSON wrote before clips encoded themselves:
// encoding/json, which does not know AppendJSON, with HTML escaping off.
func reflectJSON(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	testutil.NoError(t, enc.Encode(v))
	return buf.Bytes()
}

func checkClip(t *testing.T, c *Clip) {
	t.Helper()
	got, err := c.AppendJSON(nil)
	testutil.NoError(t, err)
	if want := reflectJSON(t, c); !bytes.Equal(append(got, '\n'), want) {
		t.Fatalf("clip encoding differs from encoding/json\n got: %s\nwant: %s", got, want)
	}
}

// TestEncodeMatchesEncodingJSON is the drift guard: a field added to Clip,
// Rendition, games.Ref or users.Summary is filled here by reflection, so
// encoding/json writes it and the hand-written encoder must too.
func TestEncodeMatchesEncodingJSON(t *testing.T) {
	for _, mode := range []fillMode{fillFull, fillEmpty, fillEmptyLists} {
		f := &valueFiller{t: t, mode: mode, rng: rand.New(rand.NewPCG(uint64(mode), 7))}
		for range 20 {
			c := f.clip()
			checkClip(t, &c)
		}
	}
	// The mentions pointer set to a nil slice encodes as null.
	var c Clip
	var none []users.Summary
	c.Mentions = &none
	checkClip(t, &c)
	checkClip(t, nil)
}

// TestEncodeRandomClips compares both encoders on random clips and on pages
// of them as httpx.OK writes them.
func TestEncodeRandomClips(t *testing.T) {
	f := &valueFiller{t: t, mode: fillRandom, rng: rand.New(rand.NewPCG(1, 2))}
	page := make([]Clip, 0, 8)
	for i := range 5000 {
		c := f.clip()
		checkClip(t, &c)
		page = append(page, c)
		if len(page) == cap(page) {
			next := ""
			if i%2 == 0 {
				next = f.str()
			}
			p := httpx.NewPage(page, next)
			rec := httptest.NewRecorder()
			testutil.NoError(t, httpx.OK(rec, p))
			if want := reflectJSON(t, p); !bytes.Equal(rec.Body.Bytes(), want) {
				t.Fatalf("page differs\n got: %s\nwant: %s", rec.Body.Bytes(), want)
			}
			page = page[:0]
		}
	}
}

// TestEncodeFastPath checks that pages of clips really take AppendJSON:
// encoding/json would allocate.
func TestEncodeFastPath(t *testing.T) {
	f := &valueFiller{t: t, mode: fillRandomShort, rng: rand.New(rand.NewPCG(3, 4))}
	items := make([]Clip, 24)
	for i := range items {
		items[i] = f.clip()
	}
	page := httpx.NewPage(items, "next")
	buf := make([]byte, 0, 1<<20)
	allocs := testing.AllocsPerRun(20, func() {
		var err error
		if buf, err = page.AppendJSON(buf[:0]); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Errorf("encoding a page of clips allocates %v times; is it falling back to encoding/json?", allocs)
	}
}

func FuzzEncodeClip(f *testing.F) {
	f.Add(uint64(1), uint64(2))
	f.Add(uint64(0), uint64(0))
	f.Fuzz(func(t *testing.T, a, b uint64) {
		vf := &valueFiller{t: t, mode: fillRandom, rng: rand.New(rand.NewPCG(a, b))}
		c := vf.clip()
		checkClip(t, &c)
	})
}

func BenchmarkEncodePage(b *testing.B) {
	f := &valueFiller{mode: fillRandomShort, rng: rand.New(rand.NewPCG(3, 4))}
	items := make([]Clip, 24)
	for i := range items {
		items[i] = f.clip()
	}
	page := httpx.NewPage(items, "next")
	b.Run("append", func(b *testing.B) {
		buf := make([]byte, 0, 1<<16)
		b.ReportAllocs()
		for b.Loop() {
			buf, _ = page.AppendJSON(buf[:0])
		}
		b.SetBytes(int64(len(buf)))
	})
	b.Run("reflect", func(b *testing.B) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		b.ReportAllocs()
		for b.Loop() {
			buf.Reset()
			_ = enc.Encode(page)
		}
		b.SetBytes(int64(buf.Len()))
	})
}
