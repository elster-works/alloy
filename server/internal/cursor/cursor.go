// Package cursor is the opaque list cursor codec: a JSON object encoded as
// unpadded base64url. Clients send back exactly what the server returned, so
// every decoding problem, from bad base64 to a field of the wrong type, is
// the same 400 invalid_cursor.
package cursor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Fields is a decoded cursor: its top-level JSON members, undecoded.
type Fields map[string]json.RawMessage

// Encode marshals v (a struct or map that encodes as a JSON object) and
// returns it as unpadded base64url.
func Encode(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		// Cursor payloads are server-built structs of strings and numbers;
		// failing to encode one is a programming error.
		panic("cursor: encode: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// Decode parses a cursor into its fields. Anything but base64url text
// holding a JSON object is httpx.InvalidCursor().
func Decode(raw string) (Fields, error) {
	if raw == "" {
		return nil, httpx.InvalidCursor()
	}
	// RawURLEncoding rejects padding, characters outside the alphabet and a
	// dangling final character.
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, httpx.InvalidCursor()
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, httpx.InvalidCursor()
	}
	var fields Fields
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, httpx.InvalidCursor()
	}
	return fields, nil
}

func (f Fields) raw(name string) (json.RawMessage, bool) {
	value, ok := f[name]
	if !ok || bytes.Equal(value, []byte("null")) {
		return nil, false
	}
	return value, true
}

// String reads a required string that is not blank.
func (f Fields) String(name string) (string, error) {
	value, ok := f.raw(name)
	if !ok {
		return "", httpx.InvalidCursor()
	}
	var s string
	if err := json.Unmarshal(value, &s); err != nil || strings.TrimSpace(s) == "" {
		return "", httpx.InvalidCursor()
	}
	return s, nil
}

// Time reads an RFC 3339 timestamp string. Years outside 1-9999 would fail
// PostgreSQL's cast, so they are an invalid cursor rather than a database
// error.
func (f Fields) Time(name string) (time.Time, error) {
	s, err := f.String(name)
	if err != nil {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, httpx.InvalidCursor()
	}
	t = t.UTC()
	if year := t.Year(); year < 1 || year > 9999 {
		return time.Time{}, httpx.InvalidCursor()
	}
	return t, nil
}

func (f Fields) number(name string) (float64, error) {
	value, ok := f.raw(name)
	if !ok {
		return 0, httpx.InvalidCursor()
	}
	var n float64
	if err := json.Unmarshal(value, &n); err != nil {
		return 0, httpx.InvalidCursor()
	}
	return n, nil
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER: integers a client
// may see stay within it.
const maxSafeInteger = 1<<53 - 1

// NonNegativeInt reads an integer in [0, 2^53-1].
func (f Fields) NonNegativeInt(name string) (int64, error) {
	n, err := f.number(name)
	if err != nil || n < 0 || n > maxSafeInteger || n != math.Trunc(n) {
		return 0, httpx.InvalidCursor()
	}
	return int64(n), nil
}

// IntEquals checks that the field is a number equal to want, for version
// markers.
func (f Fields) IntEquals(name string, want int64) error {
	n, err := f.number(name)
	if err != nil || n != float64(want) {
		return httpx.InvalidCursor()
	}
	return nil
}

type offsetPayload struct {
	Offset int `json:"offset"`
}

// EncodeOffset builds the cursor of an offset-paged list: the index of the
// next row.
func EncodeOffset(offset int) string {
	return Encode(offsetPayload{Offset: offset})
}

// DecodeOffset reads a cursor from EncodeOffset. An empty raw value is the
// first page, offset 0.
func DecodeOffset(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	fields, err := Decode(raw)
	if err != nil {
		return 0, err
	}
	return fields.Offset()
}

// Offset reads an offset from an already decoded cursor.
func (f Fields) Offset() (int, error) {
	n, err := f.NonNegativeInt("offset")
	if err != nil || n > math.MaxInt32 {
		return 0, httpx.InvalidCursor()
	}
	return int(n), nil
}
