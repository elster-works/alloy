package cursor

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

func raw(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func isInvalid(err error) bool {
	apiErr, ok := httpx.AsError(err)
	return ok && apiErr.Code == "invalid_cursor" && apiErr.Status == 400
}

func TestRoundTrip(t *testing.T) {
	type payload struct {
		V  int    `json:"v"`
		ID string `json:"id"`
		At string `json:"at"`
		N  int64  `json:"n"`
	}
	encoded := Encode(payload{V: 1, ID: "abc", At: "2026-01-02T03:04:05.678Z", N: 9007199254740991})
	fields, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if err := fields.IntEquals("v", 1); err != nil {
		t.Error(err)
	}
	if s, err := fields.String("id"); err != nil || s != "abc" {
		t.Errorf("String = %q, %v", s, err)
	}
	if at, err := fields.Time("at"); err != nil || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 678e6, time.UTC)) {
		t.Errorf("Time = %v, %v", at, err)
	}
	if n, err := fields.NonNegativeInt("n"); err != nil || n != 9007199254740991 {
		t.Errorf("NonNegativeInt = %v, %v", n, err)
	}

}

func TestDecodeRejects(t *testing.T) {
	for name, value := range map[string]string{
		"empty":     "",
		"bad chars": "a+b/",
		"padding":   raw(`{"a":1}`) + "==",
		"dangling":  raw(`{"a":1}`) + "A",
		"not json":  raw("nope"),
		"array":     raw("[1]"),
		"string":    raw(`"x"`),
		"null":      raw("null"),
		"trailing":  raw(`{"a":1} x`),
	} {
		if _, err := Decode(value); !isInvalid(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestFieldReaders(t *testing.T) {
	fields, err := Decode(raw(`{"s":"  ","n":"1","neg":-1,"frac":1.5,"big":9007199254740992,
		"date":"not a date","year":"+010000-01-01T00:00:00Z","nul":null,"num":5}`))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]error{}
	_, checks["blank string"] = fields.String("s")
	_, checks["number as string"] = fields.String("num")
	_, checks["missing string"] = fields.String("missing")
	_, checks["null string"] = fields.String("nul")
	_, checks["string as int"] = fields.NonNegativeInt("n")
	_, checks["negative"] = fields.NonNegativeInt("neg")
	_, checks["fraction"] = fields.NonNegativeInt("frac")
	_, checks["unsafe integer"] = fields.NonNegativeInt("big")
	_, checks["bad date"] = fields.Time("date")
	_, checks["year 10000"] = fields.Time("year")
	checks["version mismatch"] = fields.IntEquals("num", 1)
	checks["version as string"] = fields.IntEquals("n", 1)
	for name, err := range checks {
		if !isInvalid(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestOffset(t *testing.T) {
	if n, err := DecodeOffset(""); err != nil || n != 0 {
		t.Errorf("empty = %d, %v", n, err)
	}
	if n, err := DecodeOffset(EncodeOffset(48)); err != nil || n != 48 {
		t.Errorf("round trip = %d, %v", n, err)
	}
	for _, bad := range []string{"x!", raw(`{"offset":-1}`), raw(`{"offset":1e12}`), raw(`{}`)} {
		if _, err := DecodeOffset(bad); !isInvalid(err) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}
