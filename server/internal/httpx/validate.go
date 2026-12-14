package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Validator collects the issues of one request part and turns them into a
// single validation_failed error, so a client sees every problem at once.
//
//	v := httpx.NewValidator("request body")
//	v.Check(len(body.Title) <= 100, "title", "Must be at most 100 characters")
//	if err := v.Err(); err != nil { return err }
type Validator struct {
	where  string
	issues []Issue
}

// NewValidator starts a validator for "request body", "query parameters" or
// "path parameters".
func NewValidator(where string) *Validator {
	return &Validator{where: where}
}

// Check records an issue when ok is false and returns ok.
func (v *Validator) Check(ok bool, path, message string) bool {
	if !ok {
		v.Add(path, message)
	}
	return ok
}

// Add records an issue unconditionally.
func (v *Validator) Add(path, message string) {
	v.issues = append(v.issues, Issue{Path: path, Message: message})
}

// Err returns the validation error, or nil when nothing failed.
func (v *Validator) Err() error {
	if len(v.issues) == 0 {
		return nil
	}
	return ValidationFailed(v.where, v.issues...)
}

// IsUUID reports whether s is a canonical 8-4-4-4-12 uuid in either case.
// It runs on every request with an id in its path, so it checks bytes
// rather than running a regular expression.
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// NewUUID returns a random version 4 uuid in its lowercase canonical form.
func NewUUID() string {
	var b [16]byte
	rand.Read(b[:]) //nolint:errcheck // never fails on supported platforms
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	out := FormatUUID(b)
	return string(out[:])
}

// FormatUUID returns the canonical lowercase UUID without allocating a string.
// The session and clip row readers can copy it straight into their own storage.
func FormatUUID(b [16]byte) [36]byte {
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return out
}

// PathUUID reads a uuid path parameter, lowercased. Postgres returns uuids
// lowercase, and in-process locks and maps key on the string, so an uppercase
// id from a request must not reach them as is. A malformed id is a 400.
func PathUUID(r *http.Request, name string) (string, error) {
	value := r.PathValue(name)
	if !IsUUID(value) {
		return "", ValidationFailed("path parameters", Issue{Path: name, Message: "Expected a UUID"})
	}
	return strings.ToLower(value), nil
}

// WithUUID passes the validated path parameter to the handler. Like any
// other handler it runs after the route's session and rate limit checks.
func WithUUID(name string, handle func(http.ResponseWriter, *http.Request, string) error) HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := PathUUID(r, name)
		if err != nil {
			return err
		}
		return handle(w, r, id)
	}
}

// Query reads typed query parameters and collects their issues.
type Query struct {
	*Validator
	values url.Values
}

func NewQuery(r *http.Request) *Query {
	return &Query{Validator: NewValidator("query parameters"), values: r.URL.Query()}
}

// Get returns the first value, or "" when the parameter is absent.
func (q *Query) Get(name string) string { return q.values.Get(name) }

// Required rejects both a missing parameter and an empty first value.
func (q *Query) Required(name string) string {
	value := q.Get(name)
	q.Check(value != "", name, "Required")
	return value
}

// Int reads an integer within [low, high], or fallback when absent.
func (q *Query) Int(name string, fallback, low, high int) int {
	raw := q.Get(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		q.Add(name, "Expected an integer")
		return fallback
	}
	if value < low || value > high {
		q.Add(name, "Must be between "+strconv.Itoa(low)+" and "+strconv.Itoa(high))
		return fallback
	}
	return value
}

// Limit reads the conventional `limit` parameter.
func (q *Query) Limit(fallback, max int) int {
	return q.Int("limit", fallback, 1, max)
}

// Enum reads a parameter that must be one of allowed, or fallback when
// absent.
func (q *Query) Enum(name, fallback string, allowed ...string) string {
	value := q.Get(name)
	if value == "" {
		return fallback
	}
	if slices.Contains(allowed, value) {
		return value
	}
	q.Add(name, "Must be one of: "+strings.Join(allowed, ", "))
	return fallback
}
