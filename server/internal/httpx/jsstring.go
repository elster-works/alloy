package httpx

import "strings"

// EncodeURIComponent matches JavaScript's encodeURIComponent for a single
// path segment.
func EncodeURIComponent(s string) string { return percentEncode(s, "-_.!~*'()", false) }

// EncodeExtValue percent-encodes the value of an extended header parameter,
// such as filename* in Content-Disposition. The safe characters are RFC 8187's
// attr-char, which unlike encodeURIComponent excludes the apostrophe that
// delimits the charset, '*' and the parentheses.
func EncodeExtValue(s string) string { return percentEncode(s, "!#$&+-.^_`|~", false) }

// EncodeFormValue matches URLSearchParams. Unlike url.QueryEscape it keeps
// '*' and percent-encodes '~'.
func EncodeFormValue(s string) string { return percentEncode(s, "*-._", true) }

func percentEncode(s, safe string, plus bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(safe, c) >= 0 {
			continue
		}
		if start == 0 {
			b.Grow(len(s) + 2)
		}
		b.WriteString(s[start:i])
		if plus && c == ' ' {
			b.WriteByte('+')
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
		start = i + 1
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}
