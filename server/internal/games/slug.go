package games

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/elster-works/funkbild/server/internal/db"
)

// reservedSlugs are path segments right below /games that mean something other
// than a game, in the API or the web app, and the Uncategorised group's slug
// and id. No game gets one as its slug: the route would hide the game's page.
//
// TestGameRoutesAreReserved compares the list with both route tables. When a
// segment joins it, rows that already have that slug need a migration.
var reservedSlugs = map[string]bool{
	"catalog":         true,
	"identify":        true,
	"lookup":          true,
	"resolve":         true,
	"search":          true,
	UncategorisedSlug: true,
	UncategorisedID:   true,
}

// IsReservedSlug reports whether no game may take slug.
func IsReservedSlug(slug string) bool { return reservedSlugs[slug] }

const (
	slugMaxLen = 48
	// Two writers can compute the same free slug; the loser retries with a
	// fresh one and the last attempt uses a random suffix.
	slugInsertAttempts = 3
)

// Slug turns a game name into its URL slug: accents stripped, lowercased,
// every run of characters other than a-z and 0-9 turned into one dash, cut
// to 48 characters and trimmed of dashes. A name with nothing left (a title
// in a non-Latin script, say) becomes "game".
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(decomposeWithoutMarks(name)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	// Cut before trimming, so a cut that ends in a dash loses it.
	slug := b.String()
	if len(slug) > slugMaxLen {
		slug = slug[:slugMaxLen]
	}
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return "game"
	}
	return slug
}

// SlugExclude names rows whose slugs do not count as taken when picking one:
// the row being renamed, and any row of the same SteamGridDB game.
type SlugExclude struct {
	GameID        string
	SteamGridDBID *int32
}

// AvailableSlug returns the slug for name, or the first free variant of it:
// base, base-variant, base-variant-2, ... and a random suffix after 9999
// taken variants. Reserved slugs are never free, except to the excluded row
// that already has one: a refresh must not change the address of a game that
// was reachable before its slug was reserved.
func AvailableSlug(ctx context.Context, q db.Querier, name string, exclude SlugExclude) (string, error) {
	base := Slug(name)
	// base holds only [a-z0-9-], none of which LIKE treats specially.
	taken := make(map[string]bool)
	own := make(map[string]bool)
	var id, slug string
	var steamgriddbID *int32
	err := db.ForEach(ctx, q, []any{&id, &steamgriddbID, &slug}, func() {
		if id == exclude.GameID ||
			exclude.SteamGridDBID != nil && steamgriddbID != nil && *steamgriddbID == *exclude.SteamGridDBID {
			own[slug] = true
			return
		}
		taken[slug] = true
	},
		`select id::text, steamgriddb_id, slug from game where slug = $1 or slug like $1 || '-%'`, base)
	if err != nil {
		return "", fmt.Errorf("load taken slugs: %w", err)
	}
	return pickSlug(base, func(slug string) bool {
		return !taken[slug] && (own[slug] || !IsReservedSlug(slug))
	}), nil
}

func pickSlug(base string, free func(slug string) bool) string {
	if free(base) {
		return base
	}
	if candidate := base + "-variant"; free(candidate) {
		return candidate
	}
	for suffix := 2; suffix < 10_000; suffix++ {
		if candidate := base + "-variant-" + strconv.Itoa(suffix); free(candidate) {
			return candidate
		}
	}
	return randomSlug(base)
}

func randomSlug(base string) string {
	var raw [4]byte
	rand.Read(raw[:]) //nolint:errcheck // never fails
	return base + "-" + hex.EncodeToString(raw[:])
}

// WithAvailableSlug runs write with a free slug for name. When a concurrent
// writer takes the same slug first, write fails on the unique index and runs
// again with a new one, the last attempt with a random suffix. write must not
// run inside a transaction it shares with other work, since a failed
// statement aborts a Postgres transaction.
func WithAvailableSlug(ctx context.Context, q db.Querier, name string, exclude SlugExclude, write func(slug string) error) error {
	for attempt := 1; ; attempt++ {
		var slug string
		if attempt < slugInsertAttempts {
			var err error
			if slug, err = AvailableSlug(ctx, q, name, exclude); err != nil {
				return err
			}
		} else {
			slug = randomSlug(Slug(name))
		}
		err := write(slug)
		if err == nil || attempt >= slugInsertAttempts || !db.IsUniqueViolation(err) {
			return err
		}
	}
}

// decomposeWithoutMarks applies NFKD and drops the combining diacritics
// block (U+0300 to U+036F), so "Pokémon" becomes "Pokemon".
func decomposeWithoutMarks(s string) string {
	decomposed := norm.NFKD.String(s)
	return strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, decomposed)
}
