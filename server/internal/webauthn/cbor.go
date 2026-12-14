package webauthn

import (
	"errors"
	"math"
	"unicode/utf8"
)

// maxCBORDepth bounds nesting. Authenticator data and COSE keys nest at most
// three levels.
const maxCBORDepth = 32

var errCBOR = errors.New("malformed CBOR")

type cborKind uint8

const (
	cborMissing cborKind = iota
	cborNumber
	cborBytes
	cborText
	cborArray
	cborMap
	cborOther // tags and simple values that WebAuthn does not interpret
)

// cborValue is one decoded data item.
type cborValue struct {
	kind cborKind
	num  int64
	raw  []byte // bytes, or the UTF-8 of a text string
	// Arrays store elements. Maps interleave keys and values.
	items []cborValue
}

func (v cborValue) text() (string, bool) {
	if v.kind != cborText {
		return "", false
	}
	return string(v.raw), true
}

func (v cborValue) mapGet(key cborValue) (cborValue, bool) {
	if v.kind != cborMap {
		return cborValue{}, false
	}
	for i := 0; i+1 < len(v.items); i += 2 {
		if sameKey(v.items[i], key) {
			return v.items[i+1], true
		}
	}
	return cborValue{}, false
}

func (v cborValue) getInt(key int) (cborValue, bool) {
	return v.mapGet(cborValue{kind: cborNumber, num: int64(key)})
}

func (v cborValue) getText(key string) (cborValue, bool) {
	return v.mapGet(cborValue{kind: cborText, raw: []byte(key)})
}

func (v cborValue) mapLen() int { return len(v.items) / 2 }

func sameKey(a, b cborValue) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case cborNumber:
		return a.num == b.num
	case cborText:
		return string(a.raw) == string(b.raw)
	}
	return false
}

// decodeCBORFirst decodes the first data item of data and returns it with the
// number of bytes it occupied. The caller checks the remaining bytes.
func decodeCBORFirst(data []byte) (cborValue, int, error) {
	return decodeCBORItem(data, 0)
}

// decodeCBORLength accepts definite lengths in their shortest encoding.
func decodeCBORLength(data []byte, argument byte) (uint64, int, error) {
	if argument < 24 {
		return uint64(argument), 1, nil
	}
	if argument > 27 {
		return 0, 0, errCBOR
	}
	// Arguments 24 through 27 introduce a 1, 2, 4 or 8 byte integer.
	width := 1 << (argument - 24)
	if len(data) <= width {
		return 0, 0, errCBOR
	}
	var n uint64
	for _, b := range data[1 : 1+width] {
		n = n<<8 | uint64(b)
	}
	minimum := [...]uint64{24, 1 << 8, 1 << 16, 1 << 32}
	if n < minimum[argument-24] || n > math.MaxInt64 {
		return 0, 0, errCBOR
	}
	return n, 1 + width, nil
}

func decodeCBORItem(data []byte, depth int) (cborValue, int, error) {
	if len(data) == 0 || depth > maxCBORDepth {
		return cborValue{}, 0, errCBOR
	}
	major, argument := data[0]>>5, data[0]&0x1f
	if major == 7 {
		// Accept false, true, null and undefined. COSE identifiers must be integers.
		if argument >= 20 && argument <= 23 {
			return cborValue{kind: cborOther}, 1, nil
		}
		return cborValue{}, 0, errCBOR
	}
	n, size, err := decodeCBORLength(data, argument)
	if err != nil {
		return cborValue{}, 0, err
	}
	switch major {
	case 0, 1:
		value := int64(n)
		if major == 1 {
			value = -value - 1
		}
		return cborValue{kind: cborNumber, num: value}, size, nil
	case 2, 3:
		if n > uint64(len(data)-size) {
			return cborValue{}, 0, errCBOR
		}
		raw := data[size : size+int(n)]
		if major == 3 {
			if !utf8.Valid(raw) {
				return cborValue{}, 0, errCBOR
			}
			return cborValue{kind: cborText, raw: raw}, size + int(n), nil
		}
		return cborValue{kind: cborBytes, raw: raw}, size + int(n), nil
	case 4, 5:
		consumed := size
		kind := cborArray
		if major == 5 {
			kind = cborMap
		}
		// Every item takes at least one byte, so a length beyond the input
		// fails in the loop; never allocate by the declared length.
		var items []cborValue
		for range n {
			key, used, err := decodeCBORItem(data[consumed:], depth+1)
			if err != nil {
				return cborValue{}, 0, err
			}
			consumed += used
			if kind == cborMap {
				// Keys are limited to strings and numbers and must be
				// unique.
				if key.kind != cborText && key.kind != cborNumber {
					return cborValue{}, 0, errCBOR
				}
				for j := 0; j < len(items); j += 2 {
					if sameKey(items[j], key) {
						return cborValue{}, 0, errCBOR
					}
				}
				value, used, err := decodeCBORItem(data[consumed:], depth+1)
				if err != nil {
					return cborValue{}, 0, err
				}
				consumed += used
				items = append(items, key, value)
				continue
			}
			items = append(items, key)
		}
		return cborValue{kind: kind, items: items}, consumed, nil
	default: // tag
		// Check the wrapped item and its length without retaining it.
		_, used, err := decodeCBORItem(data[size:], depth+1)
		if err != nil {
			return cborValue{}, 0, err
		}
		return cborValue{kind: cborOther}, size + used, nil
	}
}
