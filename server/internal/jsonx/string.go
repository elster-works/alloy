// Package jsonx shares JSON string encoding between HTTP responses and logs.
package jsonx

import "unicode/utf8"

var (
	safeASCII = safeBytes(false)
	safeHTML  = safeBytes(true)
)

func safeBytes(escapeHTML bool) (safe [256]bool) {
	for b := 0x20; b < utf8.RuneSelf; b++ {
		safe[b] = b != '"' && b != '\\'
	}
	if escapeHTML {
		safe['<'], safe['>'], safe['&'] = false, false, false
	}
	return safe
}

const hexDigits = "0123456789abcdef"

// AppendString appends a quoted string using encoding/json's escaping rules.
// The server uses SetEscapeHTML(false) for responses and the default (true)
// for logs. The fast path copies runs of ordinary ASCII in one append.
func AppendString[S string | []byte](dst []byte, s S, escapeHTML bool) []byte {
	safe := &safeASCII
	if escapeHTML {
		safe = &safeHTML
	}
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if safe[b] {
			i++
			continue
		}
		if b < utf8.RuneSelf {
			dst = append(dst, s[start:i]...)
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
			}
			i++
			start = i
			continue
		}
		// Limit the conversion for byte slices to one rune.
		n := min(len(s)-i, utf8.UTFMax)
		c, size := utf8.DecodeRuneInString(string(s[i : i+n]))
		switch {
		case c == utf8.RuneError && size == 1:
			dst = append(dst, s[start:i]...)
			dst = append(dst, `\ufffd`...)
		case c == '\u2028' || c == '\u2029':
			dst = append(dst, s[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[c&0xF])
		default:
			i += size
			continue
		}
		i += size
		start = i
	}
	dst = append(dst, s[start:]...)
	return append(dst, '"')
}
