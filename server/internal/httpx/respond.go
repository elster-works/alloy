package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Buffers larger than this are dropped instead of pooled, so one large
// response does not pin its memory for the life of the process.
const maxPooledBuffer = 128 << 10

var jsonContentType = headerValue("application/json; charset=utf-8")

// JSON writes v as the response body with the given status: through v's
// AppendJSON when it is a JSONAppender, else through encoding/json with
// HTML escaping off, followed by a newline either way. It encodes into a
// pooled buffer first so an encoding error can still become a 500 and the
// response carries a Content-Length.
func JSON(w http.ResponseWriter, status int, v any) error {
	b := bufferPool.Get().(*jsonBuffer)
	defer func() {
		if cap(b.data) <= maxPooledBuffer {
			bufferPool.Put(b)
		}
	}()

	b.data = b.data[:0]
	if a, ok := asAppender(v); ok {
		out, err := a.AppendJSON(b.data)
		if err != nil {
			return err
		}
		b.data = append(out, '\n')
	} else if err := b.enc.Encode(v); err != nil {
		return err
	}
	writeBody(w, status, jsonContentType, b.data, func() bool { return responseAcceptsGzip(w) })
	return nil
}

// IfNoneMatch evaluates RFC 9110 §13.1.2 weak ETag matching on r.
func IfNoneMatch(r *http.Request, etag string) bool {
	if etag == "" {
		return false
	}
	if IfNoneMatchAny(r) {
		return true
	}
	current := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(etag), "W/"))
	for _, rest := range r.Header["If-None-Match"] {
		// A list of entity-tags: W/"..." or "...", separated by commas. A
		// tag may itself contain commas and asterisks, so it is read up to
		// its closing quote instead of being split.
		for {
			rest = strings.TrimLeft(rest, " \t,")
			if rest == "" {
				break
			}
			tag := strings.TrimPrefix(rest, "W/")
			end := -1
			if strings.HasPrefix(tag, `"`) {
				end = strings.IndexByte(tag[1:], '"')
			}
			if end < 0 {
				// Not an entity-tag. Skip to the next list item.
				_, rest, _ = strings.Cut(rest, ",")
				continue
			}
			after := strings.TrimLeft(tag[end+2:], " \t")
			if after != "" && after[0] != ',' {
				// Something follows the closing quote: not an entity-tag.
				_, rest, _ = strings.Cut(after, ",")
				continue
			}
			if tag[:end+2] == current {
				return true
			}
			rest = after
		}
	}
	return false
}

// IfNoneMatchAny reports whether r sends If-None-Match: *, which matches
// whatever representation the client holds. The asterisk is the whole
// field: in a list it means nothing, and several field lines are a list.
func IfNoneMatchAny(r *http.Request) bool {
	values := r.Header["If-None-Match"]
	return len(values) == 1 && strings.TrimSpace(values[0]) == "*"
}

// OKWithETag sets ETag and answers 304 Not Modified when If-None-Match matches,
// otherwise writes v as JSON with 200.
func OKWithETag(w http.ResponseWriter, r *http.Request, etag string, v any) error {
	w.Header()["Etag"] = []string{etag}
	if IfNoneMatch(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	return OK(w, v)
}

// OK writes v with 200.
func OK(w http.ResponseWriter, v any) error { return JSON(w, http.StatusOK, v) }

// Created writes v with 201.
func Created(w http.ResponseWriter, v any) error { return JSON(w, http.StatusCreated, v) }

// NoContent writes 204.
func NoContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// OKResult writes a successful result or passes the error back to the router
// without starting a response.
func OKResult(w http.ResponseWriter, value any, err error) error {
	if err != nil {
		return err
	}
	return OK(w, value)
}

// NoContentResult writes 204 only when the operation succeeded.
func NoContentResult(w http.ResponseWriter, err error) error {
	if err != nil {
		return err
	}
	return NoContent(w)
}

// Page is the list envelope every list endpoint returns.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// NewPage builds a list envelope; a nil slice still encodes as [].
func NewPage[T any](items []T, nextCursor string) Page[T] {
	if items == nil {
		items = []T{}
	}
	page := Page[T]{Items: items}
	if nextCursor != "" {
		page.NextCursor = &nextCursor
	}
	return page
}

// Items is the envelope of a list that never pages.
type Items[T any] struct {
	Items []T `json:"items"`
}

// NewItems builds a non-paging list envelope; a nil slice encodes as [].
func NewItems[T any](items []T) Items[T] {
	if items == nil {
		items = []T{}
	}
	return Items[T]{Items: items}
}

// Time formats an instant the way the API promises: RFC 3339 UTC with
// millisecond precision, matching JavaScript's Date.toISOString.
type Time time.Time

const timeLayout = "2006-01-02T15:04:05.000Z"

// MarshalText makes encoding/json write Time as a JSON string. It is a
// TextMarshaler rather than a json.Marshaler because encoding/json validates
// and compacts every MarshalJSON result, which costs more than formatting
// the timestamp; the output is identical, since the text needs no escaping.
func (t Time) MarshalText() ([]byte, error) {
	return time.Time(t).UTC().AppendFormat(make([]byte, 0, len(timeLayout)), timeLayout), nil
}

func (t *Time) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return err
	}
	*t = Time(parsed)
	return nil
}

// Scan lets pgx read a timestamptz column straight into a Time.
func (t *Time) Scan(src any) error {
	switch value := src.(type) {
	case time.Time:
		*t = Time(value)
		return nil
	case nil:
		*t = Time{}
		return nil
	}
	return fmt.Errorf("httpx.Time: cannot scan %T", src)
}

// String is the wire form without quotes.
func (t Time) String() string { return time.Time(t).UTC().Format(timeLayout) }

// TimePtr converts a nullable instant.
func TimePtr(t *time.Time) *Time {
	if t == nil {
		return nil
	}
	out := Time(*t)
	return &out
}

// DefaultMaxBody is the request body limit of every route that does not set
// its own with MaxBody.
const DefaultMaxBody = 1 << 20

// ReadMultipart streams the form in wire order. Each part belongs to read
// for the duration of the call. Unread bytes are discarded before moving on.
func ReadMultipart(r *http.Request, read func(*multipart.Part) error) error {
	reader, err := r.MultipartReader()
	if err != nil {
		return UnsupportedMediaType("Expected a multipart/form-data request body")
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return MultipartReadError(err)
		}
		err = read(part)
		part.Close()
		if err != nil {
			return err
		}
	}
}

// MultipartReadError keeps the body-limit error for the router's 413.
func MultipartReadError(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return err
	}
	return BadRequest("Malformed multipart body").WithCause(err)
}

// DecodeJSON reads a JSON request body into dst. The body must be a single
// JSON value other than null; unknown fields are ignored. Problems are 400s,
// an oversized body a 413.
func DecodeJSON(r *http.Request, dst any) error {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) {
			return UnsupportedMediaType("Expected an application/json request body")
		}
	}
	dec := json.NewDecoder(r.Body)
	var raw json.RawMessage
	err := dec.Decode(&raw)
	if err == nil {
		// encoding/json leaves dst alone for null, so a null body would read
		// as an object without fields, which a PUT saves as every default.
		if string(raw) == "null" {
			return ValidationFailed("request body", Issue{Message: "Must not be null"})
		}
		err = json.Unmarshal(raw, dst)
	}
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return PayloadTooLarge("Request body is too large")
		}
		if errors.Is(err, io.EOF) {
			return ValidationFailed("request body", Issue{Message: "Expected a JSON body"})
		}
		if typeErr, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return ValidationFailed("request body", Issue{
				Path:    typeErr.Field,
				Message: "Expected " + jsonTypeName(typeErr.Type.Kind().String()),
			})
		}
		return ValidationFailed("request body", Issue{Message: "Malformed JSON"})
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return ValidationFailed("request body", Issue{Message: "Expected a single JSON value"})
	}
	return nil
}

func jsonTypeName(kind string) string {
	switch kind {
	case "string":
		return "string"
	case "bool":
		return "boolean"
	case "slice", "array":
		return "array"
	case "struct", "map":
		return "object"
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
		return "integer"
	case "float32", "float64":
		return "number"
	}
	return "a different type"
}

// Optional distinguishes an absent JSON field from an explicit null, which
// PATCH bodies need: absent leaves the value alone, null clears it.
//
//	type patch struct { Description httpx.Optional[string] `json:"description"` }
type Optional[T any] struct {
	// Set is true when the field was present, with any value.
	Set bool
	// Null is true when the field was present and null.
	Null  bool
	Value T
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Null = true
		return nil
	}
	return json.Unmarshal(data, &o.Value)
}

// Ptr returns nil when the field was absent or null, else the value.
func (o Optional[T]) Ptr() *T {
	if !o.Set || o.Null {
		return nil
	}
	return &o.Value
}
