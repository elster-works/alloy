package profiles

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/users"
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
	// GameID is required with FeedFilterGame; games.UncategorisedID selects
	// clips without a game.
	GameID string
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
		if opts.GameID == games.UncategorisedID {
			w.And("c.game_id is null")
		} else {
			w.And("c.game_id = " + w.Arg(opts.GameID) + "::uuid")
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
	var w clips.Where
	clips.PublicListing(&w, media)
	w.And("c.game_id is not null")
	// Counting per game_id before joining game keeps the hashed rows narrow.
	// Signed in, one pass over the viewer's history (through its user_id
	// index) is hash-joined, instead of a probe per listed clip.
	with, interaction, viewedJoin := "", "0", ""
	if viewerID != "" {
		with = `with viewed as (
			select distinct v.clip_id from clip_view v where v.user_id = ` + w.Arg(viewerID) + `::uuid
		)
		`
		interaction = "count(vw.clip_id)::int"
		viewedJoin = "left join viewed vw on vw.clip_id = c.id"
	}
	query := with + `select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
			k.interaction, k.clip_count
		from (
			select c.game_id, ` + interaction + ` as interaction, count(*)::int as clip_count
			from clip c
			join "user" u on u.id = c.author_id
			` + viewedJoin + `
			where ` + w.SQL() + `
			group by c.game_id
		) k
		join game g on g.id = k.game_id
		order by k.interaction desc, k.clip_count desc, g.name, g.id
		limit ` + w.Arg(limit)
	rows, err := s.pool.Query(ctx, query, w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("list feed chips: %w", err)
	}
	chips, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (FeedChip, error) {
		var c FeedChip
		err := row.Scan(&c.ID, &c.SteamGridDBID, &c.Slug, &c.Name, &c.IconURL, &c.LogoURL, &c.Interaction, &c.ClipCount)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("list feed chips: %w", err)
	}
	if chips == nil {
		chips = []FeedChip{}
	}
	return chips, nil
}

const tagSuggestionLimit = 8

// TagSuggestions is the clip editor's hashtag autocomplete: up to 8 tags
// starting with the canonicalised prefix and used by publicly listed video
// clips, most used first, then alphabetically. A prefix with nothing usable
// left answers nothing without a query.
func (s *Service) TagSuggestions(ctx context.Context, rawPrefix string) ([]string, error) {
	prefix := clips.SanitizeTag(rawPrefix)
	if prefix == "" {
		return []string{}, nil
	}
	var w clips.Where
	clips.PublicListing(&w, clips.MediaVideo)
	// "_" survives canonicalising and is a LIKE wildcard, so it is escaped.
	// (clip_id, tag) is the key of clip_tag, so count(*) counts clips.
	w.And(`t.tag like ` + w.Arg(games.EscapeLike(prefix)+"%") + ` escape '\'`)
	rows, err := s.pool.Query(ctx,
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
	tags, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("suggest tags: %w", err)
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, nil
}

// TagClips lists the publicly listed video clips carrying the canonical
// tag, keyset paged like the feed. gameID ("" for all) narrows to one game;
// the uncategorised placeholder is not special here and matches nothing.
func (s *Service) TagClips(ctx context.Context, tag, gameID string, sort clips.Sort, rawCursor string, limit int) (httpx.Page[clips.Clip], error) {
	var w clips.Where
	clips.PublicListing(&w, clips.MediaVideo)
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

// TagGames counts the publicly listed video clips carrying the canonical
// tag, uncategorised included, and breaks them down by game (no
// uncategorised entry), by count desc, name asc. One statement: the total
// is a window sum over the per-game groups.
func (s *Service) TagGames(ctx context.Context, tag string) (*TagGames, error) {
	var w clips.Where
	clips.PublicListing(&w, clips.MediaVideo)
	w.And("t.tag = " + w.Arg(tag))
	rows, err := s.pool.Query(ctx,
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
	defer rows.Close()
	out := &TagGames{Items: []games.ListItem{}}
	for rows.Next() {
		var ref games.RefRow
		var count, total int
		if err := rows.Scan(append(ref.ScanTargets(), &count, &total)...); err != nil {
			return nil, fmt.Errorf("scan tag game: %w", err)
		}
		out.ClipCount = total
		// The group of clips without a game only feeds the total.
		if r := ref.Ref(); r != nil {
			out.Items = append(out.Items, games.ListItem{Ref: *r, ClipCount: count})
		}
	}
	if err := rows.Err(); err != nil {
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

// Search is the global search box: clips, games and users matching q
// (trimmed, non-empty) as a case-insensitive substring, at most limit of
// each. The lookups run concurrently on the pool: the clip, user and local
// game statements, and SteamGridDB autocomplete followed by one statement
// keeping its hits that have visible clips (and one loading their rows when
// there are any). A SteamGridDB failure only drops its part. Results do not
// depend on the viewer.
func (s *Service) Search(ctx context.Context, q string, limit int) (*SearchResults, error) {
	pattern := "%" + games.EscapeLike(q) + "%"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg                   sync.WaitGroup
		out                  SearchResults
		upstreamGames, local []games.ListItem
		errMu                sync.Mutex
		firstErr             error
	)
	fail := func(err error) {
		errMu.Lock()
		defer errMu.Unlock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
	}
	wg.Go(func() {
		var err error
		if out.Clips, err = s.searchClips(ctx, pattern, limit); err != nil {
			fail(err)
		}
	})
	wg.Go(func() {
		var err error
		if out.Users, err = s.searchUsers(ctx, pattern, limit); err != nil {
			fail(err)
		}
	})
	wg.Go(func() {
		var err error
		if local, err = s.searchLocalGames(ctx, pattern, limit); err != nil {
			fail(err)
		}
	})
	wg.Go(func() {
		var err error
		if upstreamGames, err = s.searchSteamGridDBGames(ctx, q, limit); err != nil {
			fail(err)
		}
	})
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	out.Games = mergeGames(upstreamGames, local, limit)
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
func (s *Service) searchClips(ctx context.Context, pattern string, limit int) ([]clips.Clip, error) {
	ids := make([]string, 0, limit)
	for _, tier := range clipSearchTiers {
		if len(ids) >= limit {
			break
		}
		rows, err := s.pool.Query(ctx, tier, searchPlans, pattern, limit-len(ids))
		if err != nil {
			return nil, fmt.Errorf("search clips: %w", err)
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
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
	clips.PublicListing(&w, clips.MediaVideo)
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

// clipSearchTiers are the ranks of searchClips, each selecting the ids of
// the newest publicly listed video clips in that rank. $1 is the pattern,
// $2 how many ids the page still needs. A user's username and a game's name
// are each matched once per user or game rather than once per clip.
var clipSearchTiers = [4]string{
	// 0: title.
	`select c.id from clip c join "user" u on u.id = c.author_id
	 where ` + visibleVideoClips + ` and c.title ilike $1
	 order by c.published_at desc, c.id limit $2`,
	// 1: author username, title not matching.
	`select c.id from clip c join "user" u on u.id = c.author_id
	 where ` + visibleVideoClips + ` and u.username ilike $1 and c.title not ilike $1
	 order by c.published_at desc, c.id limit $2`,
	// 2: game name or snapshot, neither title nor username matching. The two
	// halves are unioned on their own first pages; the newest of the union
	// are the newest of either. Games are few, so the name half starts from
	// the matching games and reads each one's newest clips, which stays
	// cheap whether a name matches nothing or everything.
	`select x.id from (
		(select n.id, n.published_at
		 from game g
		 cross join lateral (
			select c.id, c.published_at from clip c join "user" u on u.id = c.author_id
			where c.game_id = g.id and ` + visibleVideoClips + `
			  and c.title not ilike $1 and u.username not ilike $1
			order by c.published_at desc, c.id limit $2
		 ) n
		 where g.name ilike $1
		 order by n.published_at desc, n.id limit $2)
		union
		(select c.id, c.published_at from clip c join "user" u on u.id = c.author_id
		 where ` + visibleVideoClips + ` and c.game ilike $1
		   and c.title not ilike $1 and u.username not ilike $1
		 order by c.published_at desc, c.id limit $2)
	 ) x
	 order by x.published_at desc, x.id limit $2`,
	// 3: description, nothing earlier matching. A clip without a game or a
	// snapshot has nothing there to match.
	`select c.id from clip c join "user" u on u.id = c.author_id
	 left join game g on g.id = c.game_id
	 where ` + visibleVideoClips + ` and c.description ilike $1
	   and c.title not ilike $1 and u.username not ilike $1
	   and (g.name ilike $1) is not true and (c.game ilike $1) is not true
	 order by c.published_at desc, c.id limit $2`,
}

// searchUsers matches enabled users by username, most ready public clips
// first. Blocks are not applied and the viewer is not excluded.
func (s *Service) searchUsers(ctx context.Context, pattern string, limit int) ([]UserListItem, error) {
	rows, err := s.pool.Query(ctx,
		`select `+users.SummaryColumns+`, u.created_at,
			(select count(*)::int from clip c
			 where c.author_id = u.id and c.status = 'ready' and c.privacy = 'public') as clip_count
		 from "user" u
		 where u.username ilike $1 and u.disabled_at is null
		 order by clip_count desc, u.username
		 limit $2`, searchPlans, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (UserListItem, error) {
		var u UserListItem
		err := row.Scan(append(u.ScanTargets(), &u.CreatedAt, &u.ClipCount)...)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	if out == nil {
		out = []UserListItem{}
	}
	return out, nil
}

// visibleVideoClips is the publicly listed video clip condition over clip c
// and "user" u.
var visibleVideoClips = func() string {
	var w clips.Where
	clips.PublicListing(&w, clips.MediaVideo)
	return w.SQL()
}()

// searchLocalGames matches games by name, slug or any visible clip's
// game-name snapshot. Counting happens after the match, so a game found
// only through snapshots counts the clips whose snapshot matched: a game
// whose name or slug matches counts all its visible clips, any other game
// the visible clips whose snapshot matches.
//
// The statement computes those two cases apart, because the OR across game
// and clip columns would read every clip. Matching games are counted one
// by one through clip_listed_game_idx. The snapshots are matched once per
// distinct (game, snapshot) pair rather than once per clip: a recursive
// skip scan over the same index visits each pair once, and only pairs that
// match and belong to a game not already counted are then counted. Usually
// a clip's snapshot is its game's name, so that second part finds nothing
// and costs one index probe per pair.
func (s *Service) searchLocalGames(ctx context.Context, pattern string, limit int) ([]games.ListItem, error) {
	rows, err := s.pool.Query(ctx,
		`with recursive matched as materialized (
			select g.id from game g where g.name ilike $1 or g.slug ilike $1
		 ), pairs(game_id, game) as (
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
		 ), counts(game_id, clip_count) as (
			select m.id, k.n
			from matched m
			cross join lateral (
				select count(*)::int as n from clip c
				where c.game_id = m.id and `+listedVideoClips+`
			) k
			where k.n > 0
			union all
			select c.game_id, count(*)::int
			from pairs p
			join clip c on c.game_id = p.game_id and c.game = p.game
			where p.game ilike $1 and p.game_id not in (select id from matched)
			  and `+listedVideoClips+`
			group by c.game_id
		 )
		 select `+games.RefColumns+`, k.clip_count
		 from counts k
		 join game g on g.id = k.game_id
		 order by k.clip_count desc, g.name, g.id
		 limit $2`, searchPlans, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search local games: %w", err)
	}
	return collectListItems(rows)
}

// listedVideoClips is visibleVideoClips over clip c alone: the author
// test is an anti-join against the (few) disabled users instead of a join
// to "user", so counts can come from clip_listed_game_idx without reading
// clip rows. Every clip has an author, so the two agree.
const listedVideoClips = `c.media_kind = 'video' and c.status = 'ready' and c.privacy = 'public'
	and c.author_id not in (select du.id from "user" du where du.disabled_at is not null)`

// searchSteamGridDBGames keeps SteamGridDB's ranked autocomplete hits that
// the catalogue has with visible clips, in SteamGridDB's order. An upstream
// failure is logged and yields nothing; only a database error fails. Two
// statements when there are hits, one when none has visible clips.
func (s *Service) searchSteamGridDBGames(ctx context.Context, q string, limit int) ([]games.ListItem, error) {
	results, err := s.games.SearchSteamGridDB(ctx, q)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil
		}
		s.log.Warn("SteamGridDB game search failed", "err", err)
		return nil, nil
	}
	if len(results) == 0 {
		return nil, nil
	}
	ids := make([]int32, len(results))
	for i, result := range results {
		ids[i] = result.ID
	}
	type hit struct {
		gameID    string
		clipCount int
	}
	rows, err := s.pool.Query(ctx,
		`select g.steamgriddb_id, g.id, count(*)::int
		 from game g
		 join clip c on c.game_id = g.id
		 join "user" u on u.id = c.author_id
		 where g.steamgriddb_id = any($1) and `+visibleVideoClips+`
		 group by g.id`, ids)
	if err != nil {
		return nil, fmt.Errorf("count SteamGridDB search games: %w", err)
	}
	hits := map[int32]hit{}
	var gameIDs []string
	for rows.Next() {
		var steamgriddbID int32
		var h hit
		if err := rows.Scan(&steamgriddbID, &h.gameID, &h.clipCount); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan SteamGridDB search game: %w", err)
		}
		hits[steamgriddbID] = h
		gameIDs = append(gameIDs, h.gameID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count SteamGridDB search games: %w", err)
	}
	if len(hits) == 0 {
		return nil, nil
	}
	// The refs come through the catalogue rather than the count query so a
	// hit whose 7-day refresh is due starts one in the background. It costs
	// a statement only when SteamGridDB found games with visible clips.
	refs, err := s.games.GetByIDs(ctx, gameIDs)
	if err != nil {
		return nil, err
	}
	out := make([]games.ListItem, 0, min(limit, len(hits)))
	for _, result := range results {
		h, ok := hits[result.ID]
		if !ok {
			continue
		}
		ref, ok := refs[h.gameID]
		if !ok {
			continue
		}
		out = append(out, games.ListItem{Ref: ref, ClipCount: h.clipCount})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func collectListItems(rows pgx.Rows) ([]games.ListItem, error) {
	defer rows.Close()
	items := []games.ListItem{}
	for rows.Next() {
		var ref games.RefRow
		var item games.ListItem
		if err := rows.Scan(append(ref.ScanTargets(), &item.ClipCount)...); err != nil {
			return nil, fmt.Errorf("scan game: %w", err)
		}
		item.Ref = *ref.Ref()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list games: %w", err)
	}
	return items, nil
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
