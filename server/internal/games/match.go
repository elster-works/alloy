package games

import (
	"context"
	"slices"
	"sync"
)

// matchMaxAliases bounds the aliases considered per query. The limit is not
// shared between queries, or one game's aliases would cost another its match.
const matchMaxAliases = 20

// NameQuery is a game as an outside source names it: its title and the other
// names it goes by.
type NameQuery struct {
	Name    string
	Aliases []string
}

// names lists the names to match, in order of preference.
func (q NameQuery) names() []string {
	return append([]string{q.Name}, q.Aliases[:min(len(q.Aliases), matchMaxAliases)]...)
}

// NameMatch is the game a NameQuery was matched to: a catalogue row, else a
// SteamGridDB game the catalogue may not hold yet, else neither.
type NameMatch struct {
	Game         *Ref
	CatalogMatch *CatalogSearchResult
}

// MatchNames finds a game for each query without creating catalogue rows
// (identifyGame). Per query, the first of these wins:
//
//   - a catalogue row matching the name, exactly and then normalized, and
//     then each alias the same way; among several rows the one weighing
//     most in the viewer's history comes first, as in LookupByName;
//   - a SteamGridDB autocomplete result for the name that matches the name
//     or an alias the same way, else the best-ranked result, with its icon
//     or logo.
//
// SteamGridDB failures never fail the call; the query is then left
// unmatched.
func (s *Service) MatchNames(ctx context.Context, queries []NameQuery, viewerID string) ([]NameMatch, error) {
	matches := make([]NameMatch, len(queries))

	var names []string
	for _, query := range queries {
		names = append(names, query.names()...)
	}
	var indexed map[string][]indexedCandidate
	if lookup := uniqueLookupNames(names, len(names)); len(lookup) > 0 {
		var err error
		if indexed, err = s.lookupIndexed(ctx, lookup, viewerID); err != nil {
			return nil, err
		}
	}

	upstream := make([]*SearchResult, len(queries))
	var wg sync.WaitGroup
	for i, query := range queries {
		if game := indexedMatch(query, indexed); game != nil {
			matches[i].Game = game
			continue
		}
		wg.Go(func() { upstream[i] = s.steamGridDBMatch(ctx, query) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var found []CatalogSearchResult
	position := map[int32]int{}
	for _, result := range upstream {
		if result == nil {
			continue
		}
		if _, dup := position[result.ID]; !dup {
			position[result.ID] = len(found)
			found = append(found, catalogSearchResult(*result))
		}
	}
	if err := s.fillSearchArtwork(ctx, found); err != nil {
		return nil, err
	}
	for i, result := range upstream {
		if result != nil {
			match := found[position[result.ID]]
			matches[i].CatalogMatch = &match
		}
	}
	return matches, nil
}

// indexedMatch picks the catalogue row for a query from lookupIndexed's
// candidates, which are ordered by score.
func indexedMatch(query NameQuery, indexed map[string][]indexedCandidate) *Ref {
	for _, name := range query.names() {
		candidates := indexed[exactNameKey(name)]
		for _, matches := range []func(indexedCandidate) bool{
			func(c indexedCandidate) bool { return c.exact },
			func(c indexedCandidate) bool { return c.normalized },
		} {
			if i := slices.IndexFunc(candidates, matches); i >= 0 {
				return &candidates[i].game
			}
		}
	}
	return nil
}

// steamGridDBMatch searches SteamGridDB for the query's name and picks one
// result, or nil when there is none or the search failed.
func (s *Service) steamGridDBMatch(ctx context.Context, query NameQuery) *SearchResult {
	results, err := s.SearchSteamGridDB(ctx, query.Name)
	if err != nil {
		s.log.Warn("SteamGridDB search failed while matching a name", "name", query.Name, "err", err)
		return nil
	}
	if len(results) == 0 {
		return nil
	}
	for _, name := range query.names() {
		for _, key := range []func(string) string{exactNameKey, normalizedNameKey} {
			want := key(name)
			if want == "" {
				continue
			}
			if i := slices.IndexFunc(results, func(r SearchResult) bool { return key(r.Name) == want }); i >= 0 {
				return &results[i]
			}
		}
	}
	return &results[0]
}
