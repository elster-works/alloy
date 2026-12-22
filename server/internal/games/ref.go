// Package games owns the game catalogue: rows resolved lazily from
// SteamGridDB or authored by admins, their artwork, and name lookup.
package games

import (
	"time"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Ref is a game as it appears on the wire wherever a game is referenced
// (the GameRef schema).
type Ref struct {
	ID            string      `json:"id"`
	SteamGridDBID *int32      `json:"steamgriddbId"`
	Source        string      `json:"source"` // "steamgriddb" | "custom"
	Name          string      `json:"name"`
	Slug          string      `json:"slug"`
	ReleaseDate   *httpx.Time `json:"releaseDate"`
	Artwork
}

// Artwork holds the four game images. Only hero and grid have placeholders.
type Artwork struct {
	HeroURL      *string `json:"heroUrl"`
	HeroBlurHash *string `json:"heroBlurHash"`
	GridURL      *string `json:"gridUrl"`
	GridBlurHash *string `json:"gridBlurHash"`
	LogoURL      *string `json:"logoUrl"`
	IconURL      *string `json:"iconUrl"`
}

// RefColumns lists the game columns behind a Ref, qualified with the alias
// g, in the order RefRow.ScanTargets reads them.
const RefColumns = `g.id, g.steamgriddb_id, g.source, g.name, g.slug, g.release_date,
	g.hero_url, g.hero_blur_hash, g.grid_url, g.grid_blur_hash, g.logo_url, g.icon_url`

// RefRow scans RefColumns. Every field is nullable so the same scan works
// behind a left join, where a clip without a game yields all nulls.
type RefRow struct {
	ID            *string
	SteamGridDBID *int32
	Source        *string
	Name          *string
	Slug          *string
	ReleaseDate   *time.Time
	Artwork
}

// ScanTargets returns the destinations for RefColumns.
func (r *RefRow) ScanTargets() []any {
	return []any{
		&r.ID, &r.SteamGridDBID, &r.Source, &r.Name, &r.Slug, &r.ReleaseDate,
		&r.HeroURL, &r.HeroBlurHash, &r.GridURL, &r.GridBlurHash, &r.LogoURL, &r.IconURL,
	}
}

// Ref converts the scanned row, or returns nil when the join found no game.
func (r *RefRow) Ref() *Ref {
	if r.ID == nil {
		return nil
	}
	art := r.Artwork
	art.HeroBlurHash = blurhash.Normalize(art.HeroBlurHash)
	art.GridBlurHash = blurhash.Normalize(art.GridBlurHash)
	return &Ref{
		ID:            *r.ID,
		SteamGridDBID: r.SteamGridDBID,
		Source:        deref(r.Source),
		Name:          deref(r.Name),
		Slug:          deref(r.Slug),
		ReleaseDate:   httpx.TimePtr(r.ReleaseDate),
		Artwork:       art,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
