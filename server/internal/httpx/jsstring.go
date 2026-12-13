package httpx

// JSLength is the length of s in UTF-16 code units, as JavaScript's
// String.prototype.length counts it: one unit per rune up to U+FFFF and two
// per rune above. Each invalid UTF-8 byte counts as one unit, as the U+FFFD
// it decodes to.
func JSLength(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xffff {
			n += 2
			continue
		}
		n++
	}
	return n
}
