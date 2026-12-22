package profiles

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/users"
)

// Feed filters (the filter parameter of listFeed).
const (
	FeedFilterAll  = "all"
	FeedFilterGame = "game"
)

// FeedOptions are the parameters of the clip feed. Ids are validated,
// lowercase uuids or "".
type FeedOptions struct {
	Filter string // FeedFilterAll or FeedFilterGame
	Media  string
	Sort   string // "recent" or "top"
	// GameID or GameSlug is required with FeedFilterGame; games.UncategorisedID
	// (or games.UncategorisedSlug) selects clips without a game.
	GameID   string
	GameSlug string
	// AuthorID narrows to one author, with FeedFilterGame only.
	AuthorID      string
	ExcludeClipID string
	Cursor        string
	Limit         int
}

// Feed lists publicly listed clips for the home and game feeds. Every sort
// is one statement.
func (s *Service) Feed(ctx context.Context, opts FeedOptions) (httpx.Page[clips.Clip], error) {
	var w clips.Where
	clips.PublicListing(&w, opts.Media)
	if opts.ExcludeClipID != "" {
		w.And("c.id <> " + w.Arg(opts.ExcludeClipID) + "::uuid")
	}
	if opts.Filter == FeedFilterGame {
		switch {
		case opts.GameID != "":
			if opts.GameID == games.UncategorisedID {
				w.And("c.game_id is null")
			} else {
				w.And("c.game_id = " + w.Arg(opts.GameID) + "::uuid")
			}
		case opts.GameSlug != "":
			if games.IsUncategorised(opts.GameSlug) {
				w.And("c.game_id is null")
			} else {
				clips.InGame(&w, opts.GameSlug)
			}
		}
		if opts.AuthorID != "" {
			w.And("c.author_id = " + w.Arg(opts.AuthorID) + "::uuid")
		}
	}
	return s.clips.ListPage(ctx, w, clips.Sort(opts.Sort), opts.Cursor, opts.Limit)
}

// FeedChip is the FeedChip schema.
type FeedChip struct {
	ID            string  `json:"id"`
	SteamGridDBID *int32  `json:"steamgriddbId"`
	Slug          string  `json:"slug"`
	Name          string  `json:"name"`
	IconURL       *string `json:"iconUrl"`
	LogoURL       *string `json:"logoUrl"`
	Interaction   int     `json:"interaction"`
	ClipCount     int     `json:"clipCount"`
}

// FeedChips lists the games with publicly listed clips of the media kind
// for the chip row above the "All" feed: by how many distinct clips of the
// game the viewer has viewed, then clip count, then name. The viewer's own
// clips count, as they do in the "All" feed, so a game only the viewer has
// posted in still gets a chip. Signed out (viewerID ""), the view history
// is not read at all. One statement.
func (s *Service) FeedChips(ctx context.Context, media, viewerID string, limit int) ([]FeedChip, error) {
	// Count per game_id using CountedClipConditions so Postgres can use an
	// Index-Only Scan on clip_listed_game_idx instead of joining "user" and
	// clip_view across every listed clip row.
	listed := games.CountedClipConditions(media)
	countsCTE := `select c.game_id, count(*)::int as clip_count
		from clip c
		where c.game_id is not null and ` + listed + `
		group by c.game_id`
	args := []any{limit}
	query := `select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
			0 as interaction, k.clip_count
		from (` + countsCTE + `) k
		join game g on g.id = k.game_id
		order by k.clip_count desc, g.name, g.id
		limit $1`
	if viewerID != "" {
		args = append(args, viewerID)
		query = `with counts as (` + countsCTE + `),
			interactions as (
				select c.game_id, count(distinct v.clip_id)::int as interaction
				from clip_view v
				join clip c on c.id = v.clip_id
				where v.user_id = $2::uuid
				  and c.game_id is not null and ` + listed + `
				group by c.game_id
			)
			select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
				coalesce(i.interaction, 0)::int as interaction, k.clip_count
			from counts k
			join game g on g.id = k.game_id
			left join interactions i on i.game_id = k.game_id
			order by interaction desc, k.clip_count desc, g.name, g.id
			limit $1`
	}
	chips, err := db.Collect(ctx, s.pool, db.Scan(func(c *FeedChip) []any {
		return []any{&c.ID, &c.SteamGridDBID, &c.Slug, &c.Name, &c.IconURL, &c.LogoURL, &c.Interaction, &c.ClipCount}
	}),
		query, args...)
	if err != nil {
		return nil, fmt.Errorf("list feed chips: %w", err)
	}
	return chips, nil
}

const tagSuggestionLimit = 8

// TagSuggestions is the clip editor's hashtag autocomplete: up to 8 tags
// starting with the canonicalised prefix and used by publicly listed video
// clips, most used first, then alphabetically. A prefix with nothing usable
// left answers nothing without a query.
func (s *Service) TagSuggestions(ctx context.Context, rawPrefix, media string) ([]string, error) {
	prefix := clips.SanitizeTag(rawPrefix)
	if prefix == "" {
		return []string{}, nil
	}
	if media == "" {
		media = clips.MediaVideo
	}
	var w clips.Where
	clips.PublicListing(&w, media)
	// "_" survives canonicalising and is a LIKE wildcard, so it is escaped.
	// (clip_id, tag) is the key of clip_tag, so count(*) counts clips.
	w.And(`t.tag like ` + w.Arg(games.EscapeLike(prefix)+"%") + ` escape '\'`)
	tags, err := db.Collect(ctx, s.pool, pgx.RowTo[string],
		`select t.tag
		 from clip_tag t
		 join clip c on c.id = t.clip_id
		 join "user" u on u.id = c.author_id
		 where `+w.SQL()+`
		 group by t.tag
		 order by count(*) desc, t.tag
		 limit `+fmt.Sprint(tagSuggestionLimit), w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("suggest tags: %w", err)
	}
	return tags, nil
}

// TagClips lists the publicly listed clips carrying the canonical
// tag, keyset paged like the feed. gameID ("" for all) narrows to one game;
// the uncategorised placeholder is not special here and matches nothing.
func (s *Service) TagClips(ctx context.Context, tag, gameID, media string, sort clips.Sort, rawCursor string, limit int) (httpx.Page[clips.Clip], error) {
	if media == "" {
		media = clips.MediaVideo
	}
	var w clips.Where
	clips.PublicListing(&w, media)
	clips.HasTag(&w, tag)
	if gameID != "" {
		w.And("c.game_id = " + w.Arg(gameID) + "::uuid")
	}
	return s.clips.ListPage(ctx, w, sort, rawCursor, limit)
}

// TagGames is the TagGames schema.
type TagGames struct {
	ClipCount int              `json:"clipCount"`
	Items     []games.ListItem `json:"items"`
}

// TagGames counts the publicly listed clips carrying the canonical
// tag, uncategorised included, and breaks them down by game (no
// uncategorised entry), by count desc, name asc. One statement: the total
// is a window sum over the per-game groups.
func (s *Service) TagGames(ctx context.Context, tag, media string) (*TagGames, error) {
	if media == "" {
		media = clips.MediaVideo
	}
	var w clips.Where
	clips.PublicListing(&w, media)
	w.And("t.tag = " + w.Arg(tag))
	out := &TagGames{Items: []games.ListItem{}}
	var ref games.RefRow
	var count int
	err := db.ForEach(ctx, s.pool, append(ref.ScanTargets(), &count, &out.ClipCount), func() {
		// The group of clips without a game only feeds the total.
		if r := ref.Ref(); r != nil {
			out.Items = append(out.Items, games.ListItem{Ref: *r, ClipCount: count})
		}
	},
		`with per_game as (
			select c.game_id, count(*)::int as clip_count
			from clip_tag t
			join clip c on c.id = t.clip_id
			join "user" u on u.id = c.author_id
			where `+w.SQL()+`
			group by c.game_id
		 )
		 select `+games.RefColumns+`, k.clip_count, (sum(k.clip_count) over ())::int
		 from per_game k
		 left join game g on g.id = k.game_id
		 order by k.clip_count desc, g.name, g.id`, w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("list tag games: %w", err)
	}
	return out, nil
}

// UserListItem is the UserListItem schema: a user search hit.
type UserListItem struct {
	users.Summary
	ClipCount int        `json:"clipCount"`
	CreatedAt httpx.Time `json:"createdAt"`
}

// SearchResults is the SearchResults schema.
type SearchResults struct {
	Clips []clips.Clip     `json:"clips"`
	Games []games.ListItem `json:"games"`
	Users []UserListItem   `json:"users"`
}

// SearchOptions controls media kind and which groups Search queries.
type SearchOptions struct {
	Query     string
	Media     string // clips.MediaVideo (default), MediaImage, or MediaAll
	Limit     int
	WantClips bool
	WantGames bool
	WantUsers bool
}

// Search is the global search box: clips, games and users matching q
// (trimmed, non-empty) as a case-insensitive substring, at most limit of
// each. Omitted groups return empty slices without querying them.
func (s *Service) Search(ctx context.Context, opts SearchOptions) (*SearchResults, error) {
	if opts.Media == "" {
		opts.Media = clips.MediaVideo
	}
	pattern := "%" + games.EscapeLike(opts.Query) + "%"
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	out := SearchResults{
		Clips: []clips.Clip{},
		Games: []games.ListItem{},
		Users: []UserListItem{},
	}
	var (
		wg                   sync.WaitGroup
		upstreamGames, local []games.ListItem
	)
	if opts.WantClips {
		wg.Go(func() {
			var err error
			if out.Clips, err = s.searchClips(ctx, pattern, opts.Media, opts.Limit); err != nil {
				cancel(err)
			}
		})
	}
	if opts.WantUsers {
		wg.Go(func() {
			var err error
			if out.Users, err = s.searchUsers(ctx, pattern, opts.Limit); err != nil {
				cancel(err)
			}
		})
	}
	if opts.WantGames {
		wg.Go(func() {
			var err error
			if local, err = s.searchLocalGames(ctx, pattern, opts.Media, opts.Limit); err != nil {
				cancel(err)
			}
		})
		if opts.Media == clips.MediaVideo {
			wg.Go(func() {
				var err error
				if upstreamGames, err = s.searchSteamGridDBGames(ctx, opts.Query, opts.Limit); err != nil {
					cancel(err)
				}
			})
		}
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if opts.WantGames {
		out.Games = mergeGames(upstreamGames, local, opts.Limit)
	}
	return &out, nil
}

// searchClips matches title, author username, game name or the clip's
// stored game-name snapshot, and description, ranked by the first of those
// that matched, then newest first: rank 0 title, 1 username, 2 game name or
// snapshot, 3 description.
//
// The ranks are disjoint, so the page is the concatenation of each rank's
// newest clips. Each rank is one statement returning ids
// (clipSearchTiers), run in rank order until the page is full; a broad term
// fills it from the title alone. Then one statement loads the page. A rank
// excludes the earlier ranks' matches by repeating their predicates, so a
// clip is in exactly one rank, as with the CASE rank of a single statement.
// Because a later rank only runs while the earlier ones are short of the
// page, those exclusions never discard more than limit-1 rows.
//
// Splitting by rank is what lets an index serve each one: an OR across
// three joined tables leaves Postgres no index to use, while a single
// predicate can walk the newest-first index when it matches most rows or
// probe its trigram index when it matches few. That choice depends on the
// pattern, so the statements run with searchPlans.
func (s *Service) searchClips(ctx context.Context, pattern, media string, limit int) ([]clips.Clip, error) {
	tiers := buildClipSearchTiers(media)
	ids := make([]string, 0, limit)
	for _, tier := range tiers {
		if len(ids) >= limit {
			break
		}
		found, err := db.Collect(ctx, s.pool, pgx.RowTo[string], tier, searchPlans, pattern, limit-len(ids))
		if err != nil {
			return nil, fmt.Errorf("search clips: %w", err)
		}
		// Separate statements see separate snapshots: a clip edited between
		// two of them could match both ranks. It keeps the first.
		for _, id := range found {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return []clips.Clip{}, nil
	}
	var w clips.Where
	clips.PublicListing(&w, media)
	return s.clips.ListByIDs(ctx, ids, &w)
}

// searchPlans makes a search statement run on the unnamed prepared
// statement, which Postgres plans for the actual pattern every time. A
// cached statement switches to a generic plan after five runs, and a
// generic plan cannot know whether "%a%" or "%quokka%" is coming: at a few
// hundred thousand clips the generic plans measured 100 times slower than
// custom ones for the terms they did not fit. Planning these small
// statements costs well under a millisecond.
const searchPlans = pgx.QueryExecModeCacheDescribe

func buildClipSearchTiers(media string) [4]string {
	switch media {
	case clips.MediaImage:
		return clipSearchTiersImage
	case clips.MediaAll:
		return clipSearchTiersAll
	default:
		return clipSearchTiersVideo
	}
}

func makeClipSearchTiers(visible string) [4]string {
	return [4]string{
		// 0: title.
		`select c.id from clip c join "user" u on u.id = c.author_id
		 where ` + visible + ` and c.title ilike $1
		 order by c.published_at desc, c.id limit $2`,
		// 1: author username, title not matching.
		`select c.id from clip c join "user" u on u.id = c.author_id
		 where ` + visible + ` and u.username ilike $1 and c.title not ilike $1
		 order by c.published_at desc, c.id limit $2`,
		// 2: game name or snapshot, neither title nor username matching.
		`select x.id from (
			(select n.id, n.published_at
			 from game g
			 cross join lateral (
				select c.id, c.published_at from clip c join "user" u on u.id = c.author_id
				where c.game_id = g.id and ` + visible + `
				  and c.title not ilike $1 and u.username not ilike $1
				order by c.published_at desc, c.id limit $2
			 ) n
			 where g.name ilike $1
			 order by n.published_at desc, n.id limit $2)
			union
			(select c.id, c.published_at from clip c join "user" u on u.id = c.author_id
			 where ` + visible + ` and c.game ilike $1
			   and c.title not ilike $1 and u.username not ilike $1
			 order by c.published_at desc, c.id limit $2)
		 ) x
		 order by x.published_at desc, x.id limit $2`,
		// 3: description, nothing earlier matching.
		`select c.id from clip c join "user" u on u.id = c.author_id
		 left join game g on g.id = c.game_id
		 where ` + visible + ` and c.description ilike $1
		   and c.title not ilike $1 and u.username not ilike $1
		   and (g.name ilike $1) is not true and (c.game ilike $1) is not true
		 order by c.published_at desc, c.id limit $2`,
	}
}

func visibleClipsSQL(media string) string {
	var w clips.Where
	clips.PublicListing(&w, media)
	return w.SQL()
}

var (
	clipSearchTiersVideo = makeClipSearchTiers(visibleClipsSQL(clips.MediaVideo))
	clipSearchTiersImage = makeClipSearchTiers(visibleClipsSQL(clips.MediaImage))
	clipSearchTiersAll   = makeClipSearchTiers(visibleClipsSQL(clips.MediaAll))
)

// searchUsers matches enabled users by username, most ready public clips
// first. Blocks are not applied and the viewer is not excluded.
func (s *Service) searchUsers(ctx context.Context, pattern string, limit int) ([]UserListItem, error) {
	out, err := db.Collect(ctx, s.pool, db.Scan(func(u *UserListItem) []any {
		return append(u.ScanTargets(), &u.CreatedAt, &u.ClipCount)
	}),
		`with matched as materialized (
			select u.id, u.username, u.display_name, u.image, u.created_at
			from "user" u
			where u.username ilike $1 and u.disabled_at is null
		 ), counts as (
			select c.author_id, count(*)::int as clip_count
			from clip c
			where c.status = 'ready' and c.privacy = 'public'
			  and c.author_id in (select id from matched)
			group by c.author_id
		 )
		 select m.id, m.username, m.display_name, m.image, m.created_at,
			coalesce(k.clip_count, 0)::int as clip_count
		 from matched m
		 left join counts k on k.author_id = m.id
		 order by clip_count desc, m.username
		 limit $2`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	return out, nil
}

// searchLocalGames matches a game by its name, its slug or the name stored on
// any of its listed clips, and counts all its listed clips of the media kind,
// as the game page does: after a rename the old name still finds the game, and
// clips carrying either name count. The distinct stored names come from
// stepping through clip_listed_game_idx one name at a time, not from reading
// every clip.
func (s *Service) searchLocalGames(ctx context.Context, pattern, media string, limit int) ([]games.ListItem, error) {
	items, err := db.Collect(ctx, s.pool, games.ScanListItem,
		`with recursive pairs(game_id, game) as (
			(select c.game_id, c.game from clip c
			 where c.status = 'ready' and c.privacy = 'public' and c.game_id is not null
			 order by c.game_id, c.game limit 1)
			union all
			select n.game_id, n.game
			from pairs p
			cross join lateral (
				select c.game_id, c.game from clip c
				where c.status = 'ready' and c.privacy = 'public'
				  and (c.game_id, c.game) > (p.game_id, p.game)
				order by c.game_id, c.game limit 1
			) n
		 ), matched as materialized (
			select g.id from game g where g.name ilike $1 or g.slug ilike $1
			union
			select p.game_id from pairs p
			where p.game ilike $1 and exists (
				select 1 from clip c
				where c.game_id = p.game_id and c.game = p.game and `+games.CountedClipConditions(clips.MediaAll)+`)
		 ), counts as (
			select c.game_id, count(*)::int as clip_count
			from clip c
			where c.game_id in (select id from matched) and `+games.CountedClipConditions(media)+`
			group by c.game_id
		 )
		 select `+games.RefColumns+`, k.clip_count
		 from counts k
		 join game g on g.id = k.game_id
		 order by k.clip_count desc, g.name, g.id
		 limit $2`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search local games: %w", err)
	}
	return items, nil
}

// steamGridDBSearchBudget caps how long global search will wait on SteamGridDB
// autocomplete before falling back to local Postgres matches.
const steamGridDBSearchBudget = 350 * time.Millisecond

// searchSteamGridDBGames keeps SteamGridDB's ranked hits in order. Only a
// database error fails the search. Single-character queries skip upstream
// autocomplete to avoid wasting external calls on broad prefixes.
func (s *Service) searchSteamGridDBGames(ctx context.Context, q string, limit int) ([]games.ListItem, error) {
	if utf8.RuneCountInString(q) < 2 {
		return nil, nil
	}
	upstreamCtx, cancel := context.WithTimeout(ctx, steamGridDBSearchBudget)
	defer cancel()
	results, err := s.games.SearchSteamGridDB(upstreamCtx, q)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil
		}
		if upstreamCtx.Err() == nil {
			s.log.Warn("SteamGridDB game search failed", "err", err)
		}
		return nil, nil
	}
	if len(results) == 0 {
		return nil, nil
	}
	ids := make([]int32, len(results))
	for i, result := range results {
		ids[i] = result.ID
	}
	hits, err := s.games.ListedBySteamGridDBIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]games.ListItem, 0, min(limit, len(hits)))
	for _, id := range ids {
		if hit, ok := hits[id]; ok {
			out = append(out, hit)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

// mergeGames concatenates the SteamGridDB hits and the local matches,
// de-duplicated by id, capped at limit.
func mergeGames(primary, fallback []games.ListItem, limit int) []games.ListItem {
	merged := make([]games.ListItem, 0, min(limit, len(primary)+len(fallback)))
	seen := make(map[string]struct{}, len(primary)+len(fallback))
	for _, list := range [2][]games.ListItem{primary, fallback} {
		for _, item := range list {
			if len(merged) >= limit {
				return merged
			}
			if _, dup := seen[item.ID]; dup {
				continue
			}
			seen[item.ID] = struct{}{}
			merged = append(merged, item)
		}
	}
	return merged
}
