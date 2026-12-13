package webauthn

import (
	"encoding/binary"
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
	cborTag
	cborBool
	cborNull
	cborUndefined
)

// cborValue is one decoded data item.
type cborValue struct {
	kind cborKind
	num  int64  // number; tag number for cborTag
	raw  []byte // bytes, or the UTF-8 of a text string
	// items holds array elements, a tag's single wrapped value, or a map's
	// keys and values interleaved (key, value, key, value, ...).
	items []cborValue
	b     bool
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
	if len(data) == 0 {
		return cborValue{}, 0, errCBOR
	}
	return decodeCBORItem(data, 0, 0)
}

// decodeCBORLength accepts definite lengths in their shortest encoding.
func decodeCBORLength(data []byte, argument byte, index int) (uint64, int, error) {
	if argument < 24 {
		return uint64(argument), 1, nil
	}
	rest := data[index+1:]
	var out uint64
	var size int
	switch argument {
	case 24:
		if len(rest) < 1 {
			return 0, 0, errCBOR
		}
		out, size = uint64(rest[0]), 2
	case 25:
		if len(rest) < 2 {
			return 0, 0, errCBOR
		}
		out, size = uint64(binary.BigEndian.Uint16(rest)), 3
	case 26:
		if len(rest) < 4 {
			return 0, 0, errCBOR
		}
		out, size = uint64(binary.BigEndian.Uint32(rest)), 5
	case 27:
		if len(rest) < 8 {
			return 0, 0, errCBOR
		}
		out, size = binary.BigEndian.Uint64(rest), 9
		if out > math.MaxInt64 {
			return 0, 0, errCBOR
		}
	default:
		return 0, 0, errCBOR
	}
	if out < 24 || size == 3 && out <= math.MaxUint8 || size == 5 && out <= math.MaxUint16 || size == 9 && out <= math.MaxUint32 {
		return 0, 0, errCBOR
	}
	return out, size, nil
}

func decodeCBORItem(data []byte, index, depth int) (cborValue, int, error) {
	if index >= len(data) {
		return cborValue{}, 0, errCBOR
	}
	if depth > maxCBORDepth {
		return cborValue{}, 0, errCBOR
	}
	head := data[index]
	major, argument := head>>5, head&0x1f
	switch major {
	case 0, 1:
		n, size, err := decodeCBORLength(data, argument, index)
		if err != nil {
			return cborValue{}, 0, err
		}
		value := int64(n)
		if major == 1 {
			value = -value - 1
		}
		return cborValue{kind: cborNumber, num: value}, size, nil
	case 2, 3:
		n, size, err := decodeCBORLength(data, argument, index)
		if err != nil {
			return cborValue{}, 0, err
		}
		start := index + size
		if n > uint64(len(data)-start) {
			return cborValue{}, 0, errCBOR
		}
		raw := data[start : start+int(n)]
		if major == 3 {
			if !utf8.Valid(raw) {
				return cborValue{}, 0, errCBOR
			}
			return cborValue{kind: cborText, raw: raw}, size + int(n), nil
		}
		return cborValue{kind: cborBytes, raw: raw}, size + int(n), nil
	case 4, 5:
		n, size, err := decodeCBORLength(data, argument, index)
		if err != nil {
			return cborValue{}, 0, err
		}
		consumed := size
		kind := cborArray
		entries := n
		if major == 5 {
			kind = cborMap
		}
		// Every item takes at least one byte, so a length beyond the input
		// fails in the loop; never allocate by the declared length.
		var items []cborValue
		for i := uint64(0); i < entries; i++ {
			key, used, err := decodeCBORItem(data, index+consumed, depth+1)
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
				value, used, err := decodeCBORItem(data, index+consumed, depth+1)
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
	case 6:
		n, size, err := decodeCBORLength(data, argument, index)
		if err != nil {
			return cborValue{}, 0, err
		}
		inner, used, err := decodeCBORItem(data, index+size, depth+1)
		if err != nil {
			return cborValue{}, 0, err
		}
		return cborValue{kind: cborTag, num: int64(n), items: []cborValue{inner}}, size + used, nil
	default: // 7
		// COSE identifiers are integers. Reject floating-point encodings.
		switch argument {
		case 20:
			return cborValue{kind: cborBool}, 1, nil
		case 21:
			return cborValue{kind: cborBool, b: true}, 1, nil
		case 22:
			return cborValue{kind: cborNull}, 1, nil
		case 23:
			return cborValue{kind: cborUndefined}, 1, nil
		}
		return cborValue{}, 0, errCBOR
	}
}
