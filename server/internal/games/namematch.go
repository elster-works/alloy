package games

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// uniqueLookupNames trims names, drops blank ones and de-duplicates them by
// exact key, keeping the first spelling, up to max names.
func uniqueLookupNames(names []string, max int) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, min(len(names), max))
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		key := exactNameKey(trimmed)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
		if len(out) >= max {
			break
		}
	}
	return out
}

// exactNameKey compares names case-insensitively, ignoring surrounding
// whitespace.
func exactNameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// Strip marks first because Unicode normalization expands ™ into TM.
var stripMarks = strings.NewReplacer("™", "", "®", "", "©", "")

// normalizedNameKey folds case and compatibility forms, and collapses
// punctuation and whitespace so "DOOM: Eternal™" and "doom eternal" match.
func normalizedNameKey(name string) string {
	return nameWords(norm.NFKC.String(stripMarks.Replace(name)), false)
}

// normalizeSearchText ranks by ASCII words, ignoring accents and ™®©.
func normalizeSearchText(value string) string {
	return nameWords(decomposeWithoutMarks(stripMarks.Replace(value)), true)
}

func nameWords(name string, asciiOnly bool) string {
	var b strings.Builder
	b.Grow(len(name))
	pendingSpace := false
	for _, r := range name {
		if (!asciiOnly || r <= unicode.MaxASCII) && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			if pendingSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pendingSpace = false
			b.WriteRune(unicode.ToLower(r))
		} else {
			pendingSpace = true
		}
	}
	return b.String()
}
