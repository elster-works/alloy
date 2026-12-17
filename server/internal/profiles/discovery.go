package profiles

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/db"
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
// posted in still gets a chip.
//
// Clip counts and their order come from games.ClipCounts, which does not
// depend on the viewer. Per request there is one statement: the chip rows
// of the leading games by count, and, signed in, the viewer's view counts
// per game with the rows of every game viewed. A chip ranks by views first,
// so the page is always among those. Signed out (viewerID ""), the view
// history is not read at all.
func (s *Service) FeedChips(ctx context.Context, media, viewerID string, limit int) ([]FeedChip, error) {
	counts, err := s.games.ClipCounts(ctx)
	if err != nil {
		return nil, err
	}
	top := counts.Ranked(media, 0, limit)
	query := `select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url, 0
		from game g where g.id = any($1::uuid[])`
	args := []any{top}
	if viewerID != "" {
		args = append(args, viewerID)
		query = `with interactions as (
				select c.game_id, count(distinct v.clip_id)::int as interaction
				from clip_view v
				join clip c on c.id = v.clip_id
				where v.user_id = $2::uuid
				  and c.game_id is not null and ` + games.CountedClipConditions(media) + `
				group by c.game_id
			)
			select g.id, g.steamgriddb_id, g.slug, g.name, g.icon_url, g.logo_url,
				coalesce(i.interaction, 0)::int
			from game g
			left join interactions i on i.game_id = g.id
			where g.id = any($1::uuid[]) or i.game_id is not null`
	}
	type ranked struct {
		FeedChip
		rank int
	}
	var rows []ranked
	var c FeedChip
	err = db.ForEach(ctx, s.pool, []any{&c.ID, &c.SteamGridDBID, &c.Slug, &c.Name, &c.IconURL, &c.LogoURL, &c.Interaction}, func() {
		// A game viewed but without clips in the counts is no chip, as it
		// would not be in a statement counting now either.
		if rank := counts.Rank(c.ID, media); rank >= 0 {
			c.ClipCount = counts.Game(c.ID, media)
			rows = append(rows, ranked{c, rank})
		}
	}, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list feed chips: %w", err)
	}
	slices.SortFunc(rows, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(b.Interaction, a.Interaction), cmp.Compare(a.rank, b.rank))
	})
	chips := make([]FeedChip, 0, min(limit, len(rows)))
	for _, row := range rows[:min(limit, len(rows))] {
		chips = append(chips, row.FeedChip)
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
//
// A search holds at most one connection and runs its statements on it in
// turn: the user and game matches as one pipelined batch, the clip ranks,
// then the rows of the games shown. Game clip counts come from
// games.ClipCounts, read before the connection is taken because counting
// may need a connection of its own. Only the SteamGridDB autocomplete runs
// alongside, as an HTTP call; if it is still running when the rest is done,
// the connection goes back to the pool until it answers.
func (s *Service) Search(ctx context.Context, opts SearchOptions) (*SearchResults, error) {
	if opts.Media == "" {
		opts.Media = clips.MediaVideo
	}
	pattern := "%" + games.EscapeLike(opts.Query) + "%"
	out := SearchResults{
		Clips: []clips.Clip{},
		Games: []games.ListItem{},
		Users: []UserListItem{},
	}

	var upstream <-chan []games.SearchResult
	var counts *games.ClipCounts
	if opts.WantGames {
		if opts.Media == clips.MediaVideo {
			upstream = s.searchSteamGridDB(ctx, opts.Query)
		}
		var err error
		if counts, err = s.games.ClipCounts(ctx); err != nil {
			return nil, err
		}
	}

	q, release, err := s.searchConn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { release() }()

	var local []gameCandidate
	if opts.WantUsers || opts.WantGames {
		batch := &pgx.Batch{}
		if opts.WantUsers {
			batch.Queue(searchUsersSQL, pattern, opts.Limit).Query(func(rows pgx.Rows) error {
				users, err := pgx.CollectRows(rows, scanUserListItem)
				if err != nil {
					return fmt.Errorf("search users: %w", err)
				}
				out.Users = users
				return nil
			})
		}
		if opts.WantGames {
			queueLocalGames(batch, counts, pattern, opts.Media, opts.Limit, &local)
		}
		if err := q.SendBatch(ctx, batch).Close(); err != nil {
			return nil, err
		}
	}

	if opts.WantClips {
		if out.Clips, err = s.searchClips(ctx, q, pattern, opts.Media, opts.Limit); err != nil {
			return nil, err
		}
	}

	if opts.WantGames {
		var steamGridDB []int32
		if upstream != nil {
			var results []games.SearchResult
			select {
			case results = <-upstream:
			default:
				// Nobody else may use the connection while SteamGridDB
				// answers, so it goes back to the pool meanwhile.
				release()
				release = func() {}
				results = <-upstream
				// Into new variables: a failed acquire returns no release
				// function, and the deferred call still runs.
				conn, again, err := s.searchConn(ctx)
				if err != nil {
					return nil, err
				}
				q, release = conn, again
			}
			for _, result := range results {
				steamGridDB = append(steamGridDB, result.ID)
			}
		}
		if out.Games, err = s.searchGames(ctx, q, counts, local, steamGridDB, opts.Limit); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// searchQuerier is what a search runs its statements on: one connection,
// or whatever Service was built with when that cannot hand one out (a
// transaction in tests).
type searchQuerier interface {
	db.Querier
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

func (s *Service) searchConn(ctx context.Context) (searchQuerier, func(), error) {
	if pool, ok := s.pool.(interface {
		Acquire(context.Context) (*pgxpool.Conn, error)
	}); ok {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("search: %w", err)
		}
		return conn, conn.Release, nil
	}
	if q, ok := s.pool.(searchQuerier); ok {
		return q, func() {}, nil
	}
	return nil, nil, fmt.Errorf("search: %T cannot run a batch", s.pool)
}

// searchClips matches title, author username, game name or the clip's
// stored game-name snapshot, and description, ranked by the first of those
// that matched, then newest first: rank 0 title, 1 username, 2 game name or
// snapshot, 3 description.
//
// The ranks are disjoint, so the page is the concatenation of each rank's
// newest clips. Rank 0 reads whole clips in one statement; a broad term
// fills the page from the title alone, and that is the whole search for
// clips. Otherwise each later rank is one statement returning ids
// (clipSearchTiers), run in rank order until the page is full, and one
// more statement loads those clips. A rank excludes the earlier ranks'
// matches by repeating their predicates, so a clip is in exactly one rank,
// as with the CASE rank of a single statement. Because a later rank only
// runs while the earlier ones are short of the page, those exclusions never
// discard more than limit-1 rows.
//
// Splitting by rank is what lets an index serve each one: an OR across
// three joined tables leaves Postgres no index to use, while a single
// predicate can walk the newest-first index when it matches most rows or
// probe its trigram index when it matches few. That choice depends on the
// pattern, so the statements run with searchPlans.
func (s *Service) searchClips(ctx context.Context, q db.Querier, pattern, media string, limit int) ([]clips.Clip, error) {
	store := clips.NewStore(customPlans{q})
	var w clips.Where
	clips.PublicListing(&w, media)
	byTitle := w.Clone()
	byTitle.And("c.title ilike " + byTitle.Arg(pattern))
	found, err := store.List(ctx, &clips.Query{Where: byTitle, OrderBy: clips.SortRecent.OrderBy(), Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("search clips: %w", err)
	}
	if len(found) >= limit {
		return found, nil
	}
	ids := make([]string, 0, limit)
	for i := range found {
		ids = append(ids, found[i].ID)
	}
	more := len(ids)
	for _, tier := range buildClipSearchTiers(media) {
		if len(ids) >= limit {
			break
		}
		next, err := db.Collect(ctx, q, pgx.RowTo[string], tier, searchPlans, pattern, limit-len(ids))
		if err != nil {
			return nil, fmt.Errorf("search clips: %w", err)
		}
		// Separate statements see separate snapshots: a clip edited between
		// two of them could match both ranks. It keeps the first.
		for _, id := range next {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == more {
		return found, nil
	}
	rest, err := store.ListByIDs(ctx, ids[more:], &w)
	if err != nil {
		return nil, err
	}
	return append(found, rest...), nil
}

// customPlans runs every query through q with searchPlans, so a clips.Store
// over it plans for the actual pattern.
type customPlans struct{ db.Querier }

func (q customPlans) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return q.Querier.Query(ctx, sql, append([]any{searchPlans}, args...)...)
}

// searchPlans makes a search statement run on the unnamed prepared
// statement, which Postgres plans for the actual pattern every time. A
// cached statement switches to a generic plan after five runs, and a
// generic plan cannot know whether "%a%" or "%quokka%" is coming: at a few
// hundred thousand clips the generic plans measured 100 times slower than
// custom ones for the terms they did not fit. Planning these small
// statements costs well under a millisecond.
const searchPlans = pgx.QueryExecModeCacheDescribe

func buildClipSearchTiers(media string) [3]string {
	switch media {
	case clips.MediaImage:
		return clipSearchTiersImage
	case clips.MediaAll:
		return clipSearchTiersAll
	default:
		return clipSearchTiersVideo
	}
}

// makeClipSearchTiers builds ranks 1 to 3 (rank 0, the title, is a clip
// listing of its own).
func makeClipSearchTiers(visible string) [3]string {
	return [3]string{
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

// searchUsersSQL matches enabled users by username, most ready public clips
// first. Blocks are not applied and the viewer is not excluded. $1 is the
// pattern, $2 the limit.
const searchUsersSQL = `with matched as materialized (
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
	 limit $2`

var scanUserListItem = db.Scan(func(u *UserListItem) []any {
	return append(u.ScanTargets(), &u.CreatedAt, &u.ClipCount)
})

// searchGamesSQL finds the games a search shows from this instance: those
// whose name or slug matches, and, for the others, each clip-name snapshot
// that matches (games.ClipCounts.Renamed, $2 and $3). Rows are game id and snapshot index (-1 for a name
// match) in the games' name order, the tie-break after the count.
const searchGamesSQL = `select x.id, x.snapshot from (
		select g.id, g.name, -1 as snapshot
		from game g where g.name ilike $1 or g.slug ilike $1
		union all
		select g.id, g.name, s.i::int - 1
		from unnest($2::uuid[], $3::text[]) with ordinality s(game_id, game, i)
		join game g on g.id = s.game_id
		where s.game ilike $1 and not (g.name ilike $1 or g.slug ilike $1)
	 ) x
	 order by x.name, x.id, x.snapshot`

// searchGamesByClipsSQL is searchGamesSQL for when games.ClipCounts kept no
// snapshots (more than it caps): the second part counts the listed clips of
// the media kind whose snapshot matches, per game whose name does not. Rows
// are game id and that count (-1 for a name match), in the same order.
func searchGamesByClipsSQL(media string) string {
	return `select x.id, x.n from (
		select g.id, g.name, -1 as n
		from game g where g.name ilike $1 or g.slug ilike $1
		union all
		select g.id, g.name, count(*)::int
		from clip c
		join game g on g.id = c.game_id
		where ` + games.CountedClipConditions(media) + `
		  and c.game ilike $1 and not (g.name ilike $1 or g.slug ilike $1)
		group by g.id, g.name
	 ) x
	 order by x.name, x.id`
}

type gameCandidate struct {
	id    string
	count int
}

// queueLocalGames queues searchGamesSQL (or searchGamesByClipsSQL when the
// counts kept no snapshots) and, when it has run, sets *out to the matches
// by count desc, then name and id, at most limit. A game matched by name
// counts all its listed clips of the media kind, one matched only by
// snapshots the clips carrying those. Games without such clips drop out.
func queueLocalGames(batch *pgx.Batch, counts *games.ClipCounts, pattern, media string, limit int, out *[]gameCandidate) {
	renamed, kept := counts.Renamed()
	var queued *pgx.QueuedQuery
	if kept {
		ids, names := make([]string, len(renamed)), make([]string, len(renamed))
		for i := range renamed {
			ids[i], names[i] = renamed[i].GameID, renamed[i].Name
		}
		queued = batch.Queue(searchGamesSQL, pattern, ids, names)
	} else {
		queued = batch.Queue(searchGamesByClipsSQL(media), pattern)
	}
	queued.Query(func(rows pgx.Rows) error {
		var found []gameCandidate
		var id string
		// The second column: a snapshot's index, or without kept snapshots
		// a count. Negative for a game matched by name.
		var n int
		_, err := pgx.ForEachRow(rows, []any{&id, &n}, func() error {
			count := n
			switch {
			case n < 0:
				count = counts.Game(id, media)
			case kept && n < len(renamed):
				count = renamed[n].Count(media)
			case kept:
				count = 0
			}
			// A game's rows are adjacent: its snapshots add up.
			if n := len(found); n > 0 && found[n-1].id == id {
				found[n-1].count += count
			} else {
				found = append(found, gameCandidate{id, count})
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("search local games: %w", err)
		}
		found = slices.DeleteFunc(found, func(c gameCandidate) bool { return c.count == 0 })
		slices.SortStableFunc(found, func(a, b gameCandidate) int { return cmp.Compare(b.count, a.count) })
		*out = found[:min(limit, len(found))]
		return nil
	})
}

// steamGridDBSearchBudget caps how long global search will wait on SteamGridDB
// autocomplete before falling back to local Postgres matches.
const steamGridDBSearchBudget = 350 * time.Millisecond

// searchSteamGridDB starts SteamGridDB's autocomplete and delivers its
// ranked hits, or none on failure, timeout or a single-character query (too
// broad to spend an upstream call on). It reads no database.
func (s *Service) searchSteamGridDB(ctx context.Context, q string) <-chan []games.SearchResult {
	out := make(chan []games.SearchResult, 1)
	if utf8.RuneCountInString(q) < 2 {
		out <- nil
		return out
	}
	go func() {
		upstreamCtx, cancel := context.WithTimeout(ctx, steamGridDBSearchBudget)
		defer cancel()
		results, err := s.games.SearchSteamGridDB(upstreamCtx, q)
		if err != nil && ctx.Err() == nil && upstreamCtx.Err() == nil {
			s.log.Warn("SteamGridDB game search failed", "err", err)
		}
		out <- results
	}()
	return out
}

// searchGames reads the rows of the games a search shows, local matches and
// SteamGridDB hits with public videos alike, in one statement, and puts the
// SteamGridDB hits first in their ranked order. A game deleted since it
// matched is left out.
func (s *Service) searchGames(ctx context.Context, q searchQuerier, counts *games.ClipCounts, local []gameCandidate, steamGridDB []int32, limit int) ([]games.ListItem, error) {
	ids := make([]string, len(local))
	for i, c := range local {
		ids[i] = c.id
	}
	refs, hits, err := s.games.SearchRows(ctx, q, counts, ids, steamGridDB)
	if err != nil {
		return nil, err
	}
	upstream := make([]games.ListItem, 0, min(limit, len(hits)))
	for _, id := range steamGridDB {
		if hit, ok := hits[id]; ok {
			upstream = append(upstream, hit)
			if len(upstream) == limit {
				break
			}
		}
	}
	matched := make([]games.ListItem, 0, len(local))
	for _, c := range local {
		if ref, ok := refs[c.id]; ok {
			matched = append(matched, games.ListItem{Ref: ref, ClipCount: c.count})
		}
	}
	return mergeGames(upstream, matched, limit), nil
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
