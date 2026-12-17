package games

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// Icons for the first few autocomplete rows; the rest render without one.
// Known games answer from their rows, unknown ones cost SteamGridDB calls.
const catalogSearchArtworkLimit = 12

// CatalogSearchResult is a SteamGridDB autocomplete hit as the game picker
// shows it (the CatalogGameSearchResult schema). ID is the SteamGridDB id.
type CatalogSearchResult struct {
	ID          int32       `json:"id"`
	Name        string      `json:"name"`
	ReleaseDate *httpx.Time `json:"releaseDate"`
	Types       []string    `json:"types"`
	Verified    *bool       `json:"verified"`
	IconURL     *string     `json:"iconUrl"`
	LogoURL     *string     `json:"logoUrl"`
}

// SearchSteamGridDB returns SteamGridDB's autocomplete results for query,
// re-ranked by the local score. A blank query returns nothing without a
// call.
func (s *Service) SearchSteamGridDB(ctx context.Context, query string) ([]SearchResult, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, nil
	}
	results, err := s.sgdb.Search(ctx, trimmed)
	if err != nil {
		return nil, err
	}
	return rankSearchResults(results, trimmed), nil
}

// SearchRows reads, in one statement through q (the connection a search
// runs on), the games global search shows: refs for the local matches by
// id, and the SteamGridDB hits that have public videos, keyed by
// SteamGridDB id, with a due refresh started for those. Counts come from
// counts. It reads nothing when both lists are empty.
func (s *Service) SearchRows(ctx context.Context, q db.Querier, counts *ClipCounts, ids []string, steamGridDBIDs []int32) (map[string]Ref, map[int32]ListItem, error) {
	refs := make(map[string]Ref, len(ids))
	hits := make(map[int32]ListItem)
	if len(ids) == 0 && len(steamGridDBIDs) == 0 {
		return refs, hits, nil
	}
	var c cachedRow
	err := db.ForEach(ctx, q, c.scanTargets(), func() {
		ref := c.row.Ref()
		if slices.Contains(ids, ref.ID) {
			refs[ref.ID] = *ref
		}
		if c.row.SteamGridDBID == nil || !slices.Contains(steamGridDBIDs, *c.row.SteamGridDBID) {
			return
		}
		if n := counts.Game(ref.ID, MediaVideo); n > 0 {
			s.maybeRefresh(&c)
			hits[*c.row.SteamGridDBID] = ListItem{Ref: *ref, ClipCount: n}
		}
	},
		`select `+cachedColumns+` from game g
		 where g.id = any($1::uuid[]) or g.steamgriddb_id = any($2)`, ids, steamGridDBIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("load search games: %w", err)
	}
	return refs, hits, nil
}

// SearchCatalog is the game picker autocomplete (searchGameCatalog): ranked
// SteamGridDB results, the first 12 with an icon, or a logo when no icon
// exists. Upstream failures are *UpstreamError.
func (s *Service) SearchCatalog(ctx context.Context, query string) ([]CatalogSearchResult, error) {
	results, err := s.SearchSteamGridDB(ctx, query)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogSearchResult, len(results))
	for i, result := range results {
		out[i] = catalogSearchResult(result)
	}
	if err := s.fillSearchArtwork(ctx, out[:min(len(out), catalogSearchArtworkLimit)]); err != nil {
		return nil, err
	}
	return out, nil
}

func catalogSearchResult(result SearchResult) CatalogSearchResult {
	out := CatalogSearchResult{
		ID:       result.ID,
		Name:     result.Name,
		Types:    result.Types,
		Verified: result.Verified,
	}
	if result.ReleaseDate != nil {
		t := httpx.Time(time.Unix(*result.ReleaseDate, 0).UTC())
		out.ReleaseDate = &t
	}
	return out
}

// fillSearchArtwork gives each result its icon, or its logo when no icon
// exists. Only a failed catalogue read is an error.
func (s *Service) fillSearchArtwork(ctx context.Context, results []CatalogSearchResult) error {
	if len(results) == 0 {
		return nil
	}
	ids := make([]int32, len(results))
	for i, result := range results {
		ids[i] = result.ID
	}
	known, err := s.knownSearchArtwork(ctx, ids)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for i := range results {
		if artwork, ok := known[results[i].ID]; ok {
			results[i].IconURL, results[i].LogoURL = artwork.icon, artwork.logo
			continue
		}
		wg.Go(func() {
			results[i].IconURL, results[i].LogoURL = s.upstreamSearchArtwork(ctx, results[i].ID)
		})
	}
	wg.Wait()
	return nil
}

type searchArtwork struct{ icon, logo *string }

// knownSearchArtwork answers for games the catalogue already has: their rows
// are the source of truth (an admin may have replaced the icon), and reading
// them costs no upstream call.
func (s *Service) knownSearchArtwork(ctx context.Context, ids []int32) (map[int32]searchArtwork, error) {
	known := make(map[int32]searchArtwork, len(ids))
	var id int32
	var artwork searchArtwork
	err := db.ForEach(ctx, s.pool, []any{&id, &artwork.icon, &artwork.logo}, func() {
		known[id] = artwork
	},
		`select steamgriddb_id, icon_url, logo_url from game where steamgriddb_id = any($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("load known search artwork: %w", err)
	}
	return known, nil
}

// upstreamSearchArtwork costs up to two listings: the icon, and the logo
// only when SteamGridDB lists no icon. Failures degrade to no artwork.
func (s *Service) upstreamSearchArtwork(ctx context.Context, id int32) (icon, logo *string) {
	iconFetch := s.sgdb.firstAsset(ctx, id, RoleIcon)
	if iconFetch.err != nil {
		s.log.Warn("failed to fetch icon", "steamgriddbId", id, "err", iconFetch.err)
		return nil, nil
	}
	if iconFetch.url != nil {
		return iconFetch.url, nil
	}
	logoFetch := s.sgdb.firstAsset(ctx, id, RoleLogo)
	if logoFetch.err != nil {
		s.log.Warn("failed to fetch logo", "steamgriddbId", id, "err", logoFetch.err)
	}
	return nil, logoFetch.url
}

// BrowseArtwork lists the SteamGridDB artwork an admin can apply to one role
// of a game, at most 60, always fresh. Upstream failures propagate (unlike
// ingestion, which degrades) so the handler can answer 502/503 instead of an
// empty picker.
func (s *Service) BrowseArtwork(ctx context.Context, steamgriddbID int32, role string) ([]Asset, error) {
	const maxArtwork = 60
	assets, err := s.sgdb.Assets(ctx, steamgriddbID, role, true)
	if err != nil {
		return nil, err
	}
	if assets == nil {
		return []Asset{}, nil
	}
	return assets[:min(len(assets), maxArtwork)], nil
}

func rankSearchResults(results []SearchResult, query string) []SearchResult {
	normalizedQuery := normalizeSearchText(query)
	if normalizedQuery == "" {
		return results
	}
	type scored struct {
		result SearchResult
		score  int
	}
	ranked := make([]scored, len(results))
	for i, result := range results {
		ranked[i] = scored{result, searchResultScore(result, normalizedQuery)}
	}
	// Stable, so equal scores keep SteamGridDB's order.
	slices.SortStableFunc(ranked, func(a, b scored) int { return b.score - a.score })
	out := make([]SearchResult, len(ranked))
	for i, entry := range ranked {
		out[i] = entry.result
	}
	return out
}

func searchResultScore(result SearchResult, normalizedQuery string) int {
	name := normalizeSearchText(result.Name)
	score := 0
	switch {
	case name == normalizedQuery:
		score += 800
	case strings.HasPrefix(name, normalizedQuery):
		score += 500
	case strings.Contains(name, normalizedQuery):
		score += 250
	}
	if result.Verified != nil && *result.Verified {
		score += 120
	}
	isGame, isAddon := false, false
	for _, kind := range result.Types {
		switch strings.ToLower(kind) {
		case "game":
			isGame = true
		case "dlc", "demo", "mod":
			isAddon = true
		}
	}
	if isGame {
		score += 80
	}
	// A release date of 0 counts as absent, as JavaScript's truthiness did.
	if result.ReleaseDate != nil && *result.ReleaseDate != 0 {
		score += 20
	}
	if isAddon {
		score -= 160
	}
	return score
}
