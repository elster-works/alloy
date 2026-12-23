package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// stdJSON is what JSON wrote before JSONAppender: encoding/json with HTML
// escaping off, trailing newline included.
func stdJSON(t testing.TB, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// awkwardStrings exercise every escaping rule.
var awkwardStrings = []string{
	"", "plain", `quote " and \ backslash`, "<script>&amp;</script>", "\x00\x01\x1f\x7f",
	"\b\f\n\r\t", "line\u2028sep\u2029para", "é ü 日本語 🎮", "\xff", "a\xc3", "\xed\xa0\x80",
	"\xf4\x90\x80\x80", "trailing \xe2\x80", "\u2027\u202a", "\ufffd", "/slash/",
}

func FuzzAppendJSONString(f *testing.F) {
	for _, s := range awkwardStrings {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		want := stdJSON(t, s)
		got := append(AppendJSONString(nil, s), '\n')
		if !bytes.Equal(got, want) {
			t.Fatalf("AppendJSONString(%q) = %s, want %s", s, got, want)
		}
	})
}

func TestAppendJSONTime(t *testing.T) {
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Time{}, "0001-01-01T00:00:00.000Z"},
		{time.Date(2026, 1, 31, 12, 0, 0, 123456789, time.FixedZone("x", 3600)), "2026-01-31T11:00:00.123Z"},
		{time.Date(1999, 12, 31, 23, 59, 59, 999999999, time.FixedZone("x", -7*3600)), "2000-01-01T06:59:59.999Z"},
		{time.Date(12345, 1, 1, 0, 0, 0, 0, time.UTC), "12345-01-01T00:00:00.000Z"},
	} {
		got := AppendJSONTime(nil, Time(tc.at))
		if string(got) != `"`+tc.want+`"` || !bytes.Equal(append(got, '\n'), stdJSON(t, Time(tc.at))) {
			t.Errorf("AppendJSONTime(%v) = %s, want %q and standard JSON agreement", tc.at, got, tc.want)
		}
	}
}

// fastItem appends its own JSON, deliberately different from what
// encoding/json would write, so tests can see which path ran.
type fastItem struct{ N int }

func (f *fastItem) AppendJSON(dst []byte) ([]byte, error) {
	if f.N < 0 {
		return dst, errors.New("negative")
	}
	return append(dst, `"fast"`...), nil
}

type slowItem struct {
	S string `json:"s"`
}

func TestPageAndItemsAppendJSON(t *testing.T) {
	next := "c<&>"
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"fast page", NewPage([]fastItem{{1}, {2}}, next), `{"items":["fast","fast"],"nextCursor":"c<&>"}`},
		{"fast page last", NewPage([]fastItem{}, ""), `{"items":[],"nextCursor":null}`},
		{"fast nil items", Page[fastItem]{}, `{"items":null,"nextCursor":null}`},
		{"fast items", NewItems([]fastItem{{1}}), `{"items":["fast"]}`},
		{"fast nil list", Items[fastItem]{}, `{"items":null}`},
		{"slow page", NewPage([]slowItem{{"<a>"}}, next), `{"items":[{"s":"<a>"}],"nextCursor":"c<&>"}`},
		{"slow items", NewItems([]slowItem{{"x"}}), `{"items":[{"s":"x"}]}`},
		{"pointer elements", NewPage([]*fastItem{{1}}, ""), `{"items":[{"N":1}],"nextCursor":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := OK(rec, c.v); err != nil {
				t.Fatal(err)
			}
			if got := rec.Body.String(); got != c.want+"\n" {
				t.Errorf("body %q, want %q", got, c.want+"\n")
			}
			if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(c.want)+1) {
				t.Errorf("Content-Length %s", got)
			}
			got, err := AppendJSONValue([]byte("prefix"), c.v)
			if err != nil || string(got) != "prefix"+c.want {
				t.Errorf("AppendJSONValue = %q, %v", got, err)
			}
		})
	}

	// Pages of reflected elements still match encoding/json exactly.
	slow := NewPage([]slowItem{{"\u2028"}, {"\xff"}}, next)
	type plain Page[slowItem]
	if got, want := mustAppend(t, slow), stdJSON(t, plain(slow)); !bytes.Equal(append(got, '\n'), want) {
		t.Errorf("slow page %s, want %s", got, want)
	}
}

// Structs embedding an appender inherit AppendJSON by promotion; they must
// still encode all their fields, through encoding/json.
type pageWithTotal struct {
	Page[fastItem]
	Total int `json:"total"`
}

type embeddingItem struct {
	*fastItem
	Extra string `json:"extra"`
}

func TestEmbeddedAppenderUsesReflection(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"page with total", pageWithTotal{NewPage([]fastItem{{1}}, ""), 3}, `{"items":[{"N":1}],"nextCursor":null,"total":3}`},
		{"pointer to it", &pageWithTotal{NewPage([]fastItem{}, "c"), 0}, `{"items":[],"nextCursor":"c","total":0}`},
		{"embedding elements", NewItems([]embeddingItem{{&fastItem{2}, "x"}}), `{"items":[{"N":2,"extra":"x"}]}`},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		if err := OK(rec, c.v); err != nil {
			t.Fatal(err)
		}
		if got := rec.Body.String(); got != c.want+"\n" {
			t.Errorf("%s: body %q, want %q", c.name, got, c.want+"\n")
		}
		if got := mustAppend(t, c.v); string(got) != c.want {
			t.Errorf("%s: AppendJSONValue %q", c.name, got)
		}
	}
}

func TestJSONAppenderError(t *testing.T) {
	rec := httptest.NewRecorder()
	err := OK(rec, NewPage([]fastItem{{1}, {-1}}, ""))
	if err == nil || rec.Body.Len() != 0 || rec.Code != 200 || rec.Header().Get("Content-Type") != "" {
		t.Fatalf("err %v, wrote %d %q", err, rec.Code, rec.Body.String())
	}
	got, err := AppendJSONValue([]byte("keep"), NewItems([]fastItem{{-1}}))
	if err == nil || string(got) != "keep" {
		t.Fatalf("AppendJSONValue = %q, %v", got, err)
	}
}

// A session-sized body: a handful of strings, nullables and timestamps.
type sessionBody struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"displayName"`
	Image       *string `json:"image"`
	Role        string  `json:"role"`
	CreatedAt   Time    `json:"createdAt"`
	UpdatedAt   Time    `json:"updatedAt"`
	ExpiresAt   Time    `json:"expiresAt"`
	LastSeenAt  *Time   `json:"lastSeenAt"`
}

func TestJSONReflectedUnchanged(t *testing.T) {
	name := "<b>&"
	now := Time(time.Date(2026, 1, 31, 12, 0, 0, 123e6, time.UTC))
	body := sessionBody{ID: "x", Username: "u\u2029", DisplayName: &name, CreatedAt: now, LastSeenAt: &now}
	rec := httptest.NewRecorder()
	if err := OK(rec, body); err != nil {
		t.Fatal(err)
	}
	if want := stdJSON(t, body); !bytes.Equal(rec.Body.Bytes(), want) {
		t.Errorf("body %s, want %s", rec.Body.Bytes(), want)
	}
	if got := mustAppend(t, body); string(got)+"\n" != rec.Body.String() {
		t.Errorf("AppendJSONValue %s", got)
	}
}

func mustAppend(t *testing.T, v any) []byte {
	t.Helper()
	out, err := AppendJSONValue(nil, v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
