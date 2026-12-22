package games

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/elster-works/funkbild/server/internal/db"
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

// nameKeyMaxChars keeps a stored key small enough for a btree index entry.
const nameKeyMaxChars = 200

// NameKey is the value of game.name_key for a game name, and of clip.game_key
// for the game name stored on a clip. Write it wherever the name is written:
// lookups find the row by it. Nil stays nil.
func NameKey(name *string) *string {
	if name == nil {
		return nil
	}
	return new(storedNameKey(*name))
}

// storedNameKey is the start of the normalized name. Lookups compare the whole
// name of the rows it selects.
func storedNameKey(name string) string {
	return db.CleanText(normalizedNameKey(name), nameKeyMaxChars)
}

// normalizedNameKey folds case and compatibility forms, and collapses
// punctuation and whitespace so "DOOM: Eternal™" and "doom eternal" match. A
// name without any letter or digit has the key "", which matches nothing.
//
// Names that are equal but for case share their key, as lookups select rows by
// it. Folding case first ensures that for letters whose compatibility form
// depends on it.
//
// The keys are stored. A change here needs a migration that sets
// game.name_key and clip.game_key to NULL, so the server computes them again.
func normalizedNameKey(name string) string {
	return nameWords(norm.NFKC.String(stripMarks.Replace(strings.ToLower(name))), false)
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
