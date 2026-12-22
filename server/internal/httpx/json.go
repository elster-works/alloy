package httpx

import (
	"encoding/json"
	"reflect"
	"sync"
	"time"

	"github.com/elster-works/funkbild/server/internal/jsonx"
)

// JSONAppender is a value that writes its own JSON. JSON, OK and Created
// use it instead of encoding/json's reflection, and so do Page and Items
// when their element type implements it (through a pointer to the element,
// so a pointer receiver works).
//
// AppendJSON appends the value's encoding to dst and returns the extended
// slice. The output must be byte for byte what encoding/json produces for
// the value with HTML escaping off, which is how JSON encodes: same key
// order, null versus absent, numbers and string escapes. AppendJSONString
// and AppendJSONTime produce those pieces; integers and booleans are
// strconv.AppendInt and strconv.AppendBool. A pointer receiver must write
// null for a nil receiver, as encoding/json does for a nil pointer.
//
// A struct that embeds a JSONAppender (say, a Page with an extra total
// field) inherits its AppendJSON through promotion, which would encode only
// the embedded value. Such types are encoded by encoding/json instead,
// which flattens the embedded fields; see ownAppender.
//
// It is not a json.Marshaler on purpose: encoding/json re-validates and
// compacts every MarshalJSON result, which costs more than its reflection.
type JSONAppender interface {
	AppendJSON(dst []byte) ([]byte, error)
}

// AppendJSONValue appends the JSON of v as JSON would encode it, without
// the trailing newline: through v's AppendJSON when it has one, else
// through encoding/json with HTML escaping off.
func AppendJSONValue(dst []byte, v any) ([]byte, error) {
	if a, ok := asAppender(v); ok {
		return a.AppendJSON(dst)
	}
	return appendReflect(dst, v)
}

// asAppender returns v as a JSONAppender when its AppendJSON is its own.
func asAppender(v any) (JSONAppender, bool) {
	a, ok := v.(JSONAppender)
	if !ok || !ownAppender(reflect.TypeOf(v)) {
		return nil, false
	}
	return a, true
}

var (
	appenderType = reflect.TypeFor[JSONAppender]()
	// ownAppenders caches ownAppender per reflect.Type.
	ownAppenders sync.Map
)

// ownAppender reports whether t (a JSONAppender) declares AppendJSON
// itself rather than promoting it from an embedded field. A type that
// embeds a JSONAppender and also declares its own AppendJSON counts as not
// owning it: it is encoded by reflection, which is correct, only slower.
func ownAppender(t reflect.Type) bool {
	if own, ok := ownAppenders.Load(t); ok {
		return own.(bool)
	}
	own := true
	s := t
	if s.Kind() == reflect.Pointer {
		s = s.Elem()
	}
	if s.Kind() == reflect.Struct {
		for i := range s.NumField() {
			f := s.Field(i)
			if f.Anonymous && (f.Type.Implements(appenderType) || reflect.PointerTo(f.Type).Implements(appenderType)) {
				own = false
				break
			}
		}
	}
	ownAppenders.Store(t, own)
	return own
}

// appendReflect appends v through encoding/json, without the newline.
func appendReflect(dst []byte, v any) ([]byte, error) {
	// Borrow the pooled encoder, pointed at dst, and give the buffer its own
	// array back so the pool keeps it.
	b := bufferPool.Get().(*jsonBuffer)
	own := b.data
	b.data = dst
	err := b.enc.Encode(v)
	out := b.data
	b.data = own
	bufferPool.Put(b)
	if err != nil {
		return dst, err
	}
	return out[:len(out)-1], nil // without Encode's newline
}

// jsonBuffer is a pooled response buffer with an encoding/json encoder
// that appends to it, for values that are not JSONAppenders.
type jsonBuffer struct {
	data []byte
	enc  *json.Encoder
}

var bufferPool = sync.Pool{New: func() any {
	b := new(jsonBuffer)
	b.enc = json.NewEncoder(b)
	b.enc.SetEscapeHTML(false)
	return b
}}

// Write is the encoder's destination.
func (b *jsonBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	return len(p), nil
}

// AppendJSON encodes each item directly when it has its own JSONAppender.
func (p Page[T]) AppendJSON(dst []byte) ([]byte, error) {
	return p.appendJSON(dst, true)
}

// AppendJSON writes the same envelope as Page without a cursor.
func (l Items[T]) AppendJSON(dst []byte) ([]byte, error) {
	return Page[T]{Items: l.Items}.appendJSON(dst, false)
}

func (p Page[T]) appendJSON(dst []byte, paged bool) ([]byte, error) {
	if _, ok := asAppender((*T)(nil)); !ok {
		if paged {
			return appendReflect(dst, p)
		}
		return appendReflect(dst, Items[T]{Items: p.Items})
	}

	out := append(dst, `{"items":`...)
	if p.Items == nil {
		out = append(out, "null"...)
	} else {
		out = append(out, '[')
		for i := range p.Items {
			if i > 0 {
				out = append(out, ',')
			}
			var err error
			out, err = any(&p.Items[i]).(JSONAppender).AppendJSON(out)
			if err != nil {
				return dst, err
			}
		}
		out = append(out, ']')
	}
	if paged {
		out = append(out, `,"nextCursor":`...)
		if p.NextCursor == nil {
			out = append(out, "null"...)
		} else {
			out = AppendJSONString(out, *p.NextCursor)
		}
	}
	return append(out, '}'), nil
}

// AppendJSONTime appends t as the JSON string Time encodes to.
func AppendJSONTime(dst []byte, t Time) []byte {
	dst = append(dst, '"')
	dst = time.Time(t).UTC().AppendFormat(dst, timeLayout)
	return append(dst, '"')
}

// AppendJSONString appends s as encoding/json writes it with HTML escaping off.
func AppendJSONString(dst []byte, s string) []byte {
	return jsonx.AppendString(dst, s, false)
}
