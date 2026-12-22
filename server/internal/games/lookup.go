package games

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

const (
	lookupMaxNames = 50
	// Each unmatched name can cost a search plus an ingest. Matching a few
	// names at a time keeps one library refresh from filling the shared
	// SteamGridDB queue on its own.
	lookupConcurrency = 4
)

// Reasons a name lookup gives (the GameNameLookupReason schema).
const (
	ReasonIndexedExact          = "indexed-exact-name"
	ReasonIndexedNormalized     = "indexed-normalized-name"
	ReasonSteamGridDBExact      = "steamgriddb-exact-name"
	ReasonSteamGridDBNormalized = "steamgriddb-normalized-name"
	ReasonNoMatch               = "no-match"
	ReasonAmbiguous             = "ambiguous"
)

// LookupResult answers one name (the GameNameLookupResult schema).
type LookupResult struct {
	Name       string `json:"name"`
	Game       *Ref   `json:"game"`
	Confidence int    `json:"confidence"`
	Reason     string `json:"reason"`
}

// indexedCandidate is a catalogue game matching a looked-up name.
type indexedCandidate struct {
	game          Ref
	exact         bool
	normalized    bool
	score         int
	personalScore int
}

// LookupByName maps a library of game names (process or window titles) to
// catalogue games, one result per unique trimmed name in input order, at
// most 50. viewerID ("" when signed out) weighs the viewer's own history.
// SteamGridDB failures never fail the call; a name then falls back to local
// candidates. A SteamGridDB match is persisted so the result carries an id.
func (s *Service) LookupByName(ctx context.Context, names []string, viewerID string) ([]LookupResult, error) {
	queries := uniqueLookupNames(names, lookupMaxNames)
	if len(queries) == 0 {
		return []LookupResult{}, nil
	}
	indexed, err := s.lookupIndexed(ctx, queries, viewerID)
	if err != nil {
		return nil, err
	}

	results := make([]LookupResult, len(queries))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(lookupConcurrency, len(queries)) {
		wg.Go(func() {
			for i := range next {
				results[i] = s.lookupOne(ctx, queries[i], indexed[exactNameKey(queries[i])])
			}
		})
	}
	for i := range queries {
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Service) lookupOne(ctx context.Context, name string, indexed []indexedCandidate) LookupResult {
	if match := confidentMatch(indexed, matchExact); match != nil {
		return indexedResult(name, match.game, ReasonIndexedExact)
	}

	upstream, err := s.SearchSteamGridDB(ctx, name)
	if err != nil {
		s.log.Warn("SteamGridDB lookup failed", "name", name, "err", err)
	}
	upstream = uniqueSearchResults(upstream)

	exact := filterResults(upstream, name, exactNameKey)
	if result, ok := s.steamGridDBResult(ctx, name, exact, indexed); ok {
		return result
	}

	if match := confidentMatch(indexed, matchNormalized); match != nil {
		return indexedResult(name, match.game, ReasonIndexedNormalized)
	}

	normalized := filterResults(upstream, name, normalizedNameKey)
	if result, ok := s.steamGridDBResult(ctx, name, normalized, indexed); ok {
		return result
	}

	if len(exact) > 1 || len(normalized) > 1 || len(indexed) > 1 {
		return LookupResult{Name: name, Reason: ReasonAmbiguous}
	}
	return LookupResult{Name: name, Reason: ReasonNoMatch}
}

func indexedResult(name string, game Ref, reason string) LookupResult {
	return LookupResult{Name: name, Game: &game, Confidence: 1, Reason: reason}
}

// steamGridDBResult picks among SteamGridDB results with a matching name. An
// indexed game among them wins (it breaks a tie between several); otherwise
// only a single result counts.
func (s *Service) steamGridDBResult(ctx context.Context, name string, results []SearchResult, indexed []indexedCandidate) (LookupResult, bool) {
	if len(results) == 0 {
		return LookupResult{}, false
	}

	var listed []indexedCandidate
	for _, candidate := range indexed {
		if candidate.game.SteamGridDBID == nil {
			continue
		}
		for _, result := range results {
			if result.ID == *candidate.game.SteamGridDBID {
				listed = append(listed, candidate)
				break
			}
		}
	}
	if match := confidentMatch(listed, matchAny); match != nil {
		reason := ReasonIndexedNormalized
		if match.exact {
			reason = ReasonIndexedExact
		}
		return indexedResult(name, match.game, reason), true
	}

	if len(results) != 1 {
		return LookupResult{}, false
	}
	// Persist the match so the returned game carries an id callers can
	// attach to a clip. A resolve failure degrades to no match rather than
	// returning an unattachable row.
	resolved, err := s.GetBySteamGridDBID(ctx, results[0].ID)
	if err != nil {
		s.log.Warn("failed to resolve SteamGridDB game", "name", name, "err", err)
		return LookupResult{}, false
	}
	if resolved == nil {
		return LookupResult{}, false
	}
	reason := ReasonSteamGridDBNormalized
	if exactNameKey(results[0].Name) == exactNameKey(name) {
		reason = ReasonSteamGridDBExact
	}
	return LookupResult{Name: name, Game: resolved, Confidence: 1, Reason: reason}, true
}

type matchMode int

const (
	matchExact matchMode = iota
	matchNormalized
	matchAny
)

// confidentMatch is a single candidate, or else the unique best score among
// the candidates with personal history, or else among those with any clips.
// Ties are not confident.
func confidentMatch(candidates []indexedCandidate, mode matchMode) *indexedCandidate {
	for _, personalOnly := range []bool{true, false} {
		var best *indexedCandidate
		tied := false
		for i := range candidates {
			c := &candidates[i]
			if personalOnly && c.personalScore == 0 {
				continue
			}
			if (mode == matchExact && !c.exact) || (mode == matchNormalized && !c.normalized) {
				continue
			}
			switch {
			case best == nil || c.score > best.score:
				best, tied = c, false
			case c.score == best.score:
				tied = true
			}
		}
		if best != nil && !tied {
			return best
		}
	}
	return nil
}

func uniqueSearchResults(results []SearchResult) []SearchResult {
	seen := make(map[int32]struct{}, len(results))
	out := make([]SearchResult, 0, len(results))
	for _, result := range results {
		if _, dup := seen[result.ID]; dup {
			continue
		}
		seen[result.ID] = struct{}{}
		out = append(out, result)
	}
	return out
}

func filterResults(results []SearchResult, name string, key func(string) string) []SearchResult {
	if len(results) == 0 {
		return nil
	}
	want := key(name)
	var out []SearchResult
	for _, result := range results {
		if key(result.Name) == want {
			out = append(out, result)
		}
	}
	return out
}

// lookupIndexed finds catalogue games whose name, or a name stored on one of
// their clips, matches a query exactly or after normalization, keyed by the
// query's exact key. queries must be trimmed and de-duplicated.
//
// A candidate's personal score is 100 per own clip of the game plus 10 per
// clip of it the viewer has viewed; its score adds the game's clip count.
func (s *Service) lookupIndexed(ctx context.Context, queries []string, viewerID string) (map[string][]indexedCandidate, error) {
	matches := make(map[string][]indexedCandidate, len(queries))
	exactKeys := make([]string, len(queries))
	normalizedQueries := make([]string, len(queries))
	patterns := make([]string, len(queries))
	for i, name := range queries {
		exactKeys[i] = exactNameKey(name)
		normalizedQueries[i] = normalizedNameKey(name)
		// Left unescaped: the pattern only prefilters rows for the exact and
		// normalized comparisons below, and a `_` wildcard is what lets
		// "Half_Life" reach "Half-Life".
		patterns[i] = "%" + name + "%"
		matches[exactKeys[i]] = nil
	}
	var viewer *string
	if viewerID != "" && httpx.IsUUID(viewerID) {
		viewer = &viewerID
	}

	var ref RefRow
	var clipNames []string
	var clipCount, viewerClips, viewerViews int
	targets := append(ref.ScanTargets(), &clipNames, &clipCount, &viewerClips, &viewerViews)
	err := db.ForEach(ctx, s.pool, targets, func() {
		game := *ref.Ref()
		exactNames := make([]string, 1, 1+len(clipNames))
		normalizedNames := make([]string, 1, 1+len(clipNames))
		exactNames[0] = exactNameKey(game.Name)
		normalizedNames[0] = normalizedNameKey(game.Name)
		for _, name := range clipNames {
			if name != "" {
				exactNames = append(exactNames, exactNameKey(name))
				normalizedNames = append(normalizedNames, normalizedNameKey(name))
			}
		}
		personal := viewerClips*100 + viewerViews*10
		for i := range queries {
			exact := slices.Contains(exactNames, exactKeys[i])
			normalized := slices.Contains(normalizedNames, normalizedQueries[i])
			if !exact && !normalized {
				continue
			}
			matches[exactKeys[i]] = append(matches[exactKeys[i]], indexedCandidate{
				game:          game,
				exact:         exact,
				normalized:    normalized,
				score:         personal + clipCount,
				personalScore: personal,
			})
		}
	},
		`with matched_games as (
			select g.id from game g
			where lower(g.name) = any($1) or g.name ilike any($2)
			union
			select distinct c.game_id from clip c
			where c.game_id is not null and (lower(c.game) = any($1) or c.game ilike any($2))
		 )
		 select `+RefColumns+`,
			coalesce(array_remove(array_agg(distinct c.game), null), array[]::text[]),
			count(distinct c.id)::int,
			count(distinct case when c.author_id = $3::uuid then c.id end)::int,
			count(distinct cv.clip_id)::int
		 from matched_games mg
		 join game g on g.id = mg.id
		 left join clip c on c.game_id = g.id
		 left join clip_view cv on cv.clip_id = c.id and cv.user_id = $3::uuid
		 group by g.id`,
		exactKeys, patterns, viewer)
	if err != nil {
		return nil, fmt.Errorf("look up indexed games: %w", err)
	}
	// MatchNames takes the first match. LookupByName requires a unique best score.
	for _, candidates := range matches {
		slices.SortFunc(candidates, func(a, b indexedCandidate) int {
			if a.score != b.score {
				return b.score - a.score
			}
			return cmp.Or(
				strings.Compare(strings.ToLower(a.game.Name), strings.ToLower(b.game.Name)),
				strings.Compare(a.game.ID, b.game.ID),
			)
		})
	}
	return matches, nil
}
