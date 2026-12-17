package games

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/users"
)

// Media filters a listing counts by (the MediaFilter schema).
const (
	MediaAll   = "all"
	MediaVideo = "video"
	MediaImage = "image"
)

// IsMediaFilter reports whether media is a valid filter value.
func IsMediaFilter(media string) bool {
	return media == MediaAll || media == MediaVideo || media == MediaImage
}

// ListItem is a game with a clip count (the GameListItem schema, and the
// AdminGame schema where the count covers every attached clip).
type ListItem struct {
	Ref
	ClipCount int `json:"clipCount"`
}

// ProfileGame is a game on a user's profile (the ProfileGame schema).
type ProfileGame struct {
	ListItem
	LastClippedAt httpx.Time `json:"lastClippedAt"`
}

// Creator is an author with their clip count in one game (the GameCreator
// schema).
type Creator struct {
	users.Summary
	ClipCount int `json:"clipCount"`
}

// Only constant media kinds are inlined so Postgres can match the partial
// indexes on public clips.
func publicClips(media string) string {
	const ready = `c.status = 'ready' and c.privacy = 'public'`
	switch media {
	case MediaVideo, MediaImage:
		return ready + ` and c.media_kind = '` + media + `'`
	}
	return ready
}

// CountedClipConditions selects listed clips over clip c alone. Excluding the
// few disabled authors lets counts read just clip_listed_game_idx, without a
// join to the user table per clip. Every clip has an author.
func CountedClipConditions(media string) string {
	return publicClips(media) + ` and c.author_id not in (select du.id from "user" du where du.disabled_at is not null)`
}

func checkMedia(media string) error {
	if !IsMediaFilter(media) {
		return fmt.Errorf("games: invalid media filter %q", media)
	}
	return nil
}

// ListGames is the games directory: games with publicly listed clips of the
// media kind, by clip count desc, name asc, id asc. When publicly listed
// clips without a game exist, the Uncategorised placeholder is position 0
// of the sequence, whatever its count. offset indexes that combined
// sequence; more reports whether anything follows the page. Counts and
// order come from ClipCounts; the rows shown are read now, so a game deleted
// since is left out.
func (s *Service) ListGames(ctx context.Context, media string, offset, limit int) (items []ListItem, more bool, err error) {
	if err := checkMedia(media); err != nil {
		return nil, false, err
	}
	counts, err := s.ClipCounts(ctx)
	if err != nil {
		return nil, false, err
	}
	total, first := counts.RankedLen(media), offset
	items = make([]ListItem, 0, min(limit, 100))
	if n := counts.Uncategorised(media); n > 0 {
		total++
		if offset == 0 && limit > 0 {
			items = append(items, ListItem{Ref: UncategorisedRef(), ClipCount: n})
		} else {
			first--
		}
	}
	ids := counts.Ranked(media, first, limit-len(items))
	refs, err := RefsByID(ctx, s.pool, ids)
	if err != nil {
		return nil, false, fmt.Errorf("list games: %w", err)
	}
	for _, id := range ids {
		if ref, ok := refs[id]; ok {
			items = append(items, ListItem{Ref: ref, ClipCount: counts.Game(id, media)})
		}
	}
	return items, total > offset+limit, nil
}

// RefsByID reads the games with these ids (absent ones are left out). It
// reads nothing for no ids.
func RefsByID(ctx context.Context, q db.Querier, ids []string) (map[string]Ref, error) {
	refs := make(map[string]Ref, len(ids))
	if len(ids) == 0 {
		return refs, nil
	}
	var ref RefRow
	err := db.ForEach(ctx, q, ref.ScanTargets(), func() {
		refs[*ref.ID] = *ref.Ref()
	}, `select `+RefColumns+` from game g where g.id = any($1::uuid[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("load games: %w", err)
	}
	return refs, nil
}

// ScanListItem reads RefColumns followed by a clip count. A missing
// game in a left join represents the Uncategorised group.
func ScanListItem(row pgx.CollectableRow) (ListItem, error) {
	var item ListItem
	err := item.scan(row)
	return item, err
}

func (item *ListItem) scan(row pgx.Row, extra ...any) error {
	var ref RefRow
	targets := append(ref.ScanTargets(), &item.ClipCount)
	if err := row.Scan(append(targets, extra...)...); err != nil {
		return err
	}
	if r := ref.Ref(); r != nil {
		item.Ref = *r
	} else {
		item.Ref = UncategorisedRef()
	}
	return nil
}

// GameDetail is the game page header (getGame): the game named by slug, or
// the Uncategorised placeholder, with its publicly listed clips of the
// media kind counted (ClipCounts). Nil when no game has the slug. A due
// refresh starts in the background.
func (s *Service) GameDetail(ctx context.Context, slug, media string) (*ListItem, error) {
	if err := checkMedia(media); err != nil {
		return nil, err
	}
	var row *cachedRow
	if !IsUncategorised(slug) {
		var err error
		if row, err = s.selectCached(ctx, `g.slug = $1`, slug); err != nil {
			return nil, fmt.Errorf("load game detail: %w", err)
		}
		if row == nil {
			return nil, nil
		}
		s.maybeRefresh(row)
	}
	counts, err := s.ClipCounts(ctx)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &ListItem{Ref: UncategorisedRef(), ClipCount: counts.Uncategorised(media)}, nil
	}
	ref := row.row.Ref()
	return &ListItem{Ref: *ref, ClipCount: counts.Game(ref.ID, media)}, nil
}

// ListCreators returns the authors of publicly listed clips of the media
// kind in a game (UncategorisedID: clips without a game), by clip count
// desc, username asc, at most limit.
func (s *Service) ListCreators(ctx context.Context, gameID, media string, limit int) ([]Creator, error) {
	if err := checkMedia(media); err != nil {
		return nil, err
	}
	gameCondition := `c.game_id = $2`
	args := []any{limit, gameID}
	if gameID == UncategorisedID {
		gameCondition = `c.game_id is null`
		args = args[:1]
	} else if !httpx.IsUUID(gameID) {
		return []Creator{}, nil
	}
	creators, err := db.Collect(ctx, s.pool, db.Scan(func(c *Creator) []any {
		return append(c.ScanTargets(), &c.ClipCount)
	}),
		`select `+users.SummaryColumns+`, count(*)::int
		 from clip c
		 join "user" u on u.id = c.author_id
		 where `+gameCondition+` and u.disabled_at is null and `+publicClips(media)+`
		 group by u.id
		 order by count(*) desc, u.username asc, u.id asc
		 limit $1`, args...)
	if err != nil {
		return nil, fmt.Errorf("list game creators: %w", err)
	}
	return creators, nil
}

const localSearchLimit = 12

// SearchLocal is the game picker's search over this instance's catalogue
// (searchGames): every row, clips or not, whose name contains q
// case-insensitively, by name asc, id asc, at most 12. q must be trimmed.
func (s *Service) SearchLocal(ctx context.Context, q string) ([]Ref, error) {
	refs, err := db.Collect(ctx, s.pool, func(row pgx.CollectableRow) (Ref, error) {
		var ref RefRow
		if err := row.Scan(ref.ScanTargets()...); err != nil {
			return Ref{}, err
		}
		return *ref.Ref(), nil
	},
		`select `+RefColumns+` from game g where g.name ilike $1
		 order by g.name asc, g.id asc limit $2`,
		"%"+EscapeLike(q)+"%", localSearchLimit)
	if err != nil {
		return nil, fmt.Errorf("search games: %w", err)
	}
	return refs, nil
}

// EscapeLike escapes \, % and _ for a LIKE pattern (backslash is Postgres's
// default escape character).
func EscapeLike(s string) string {
	return likeEscaper.Replace(s)
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// UserGames lists the games a user has authored ready clips in (videos and
// screenshots, no uncategorised entry) by the latest listing time among the
// counted clips desc, name asc, id asc. Others count only public clips;
// includePrivate (the owner or an admin) counts private and unlisted ones
// too. more reports whether anything follows the page.
func (s *Service) UserGames(ctx context.Context, userID string, includePrivate bool, offset, limit int) (items []ProfileGame, more bool, err error) {
	if !httpx.IsUUID(userID) {
		return []ProfileGame{}, false, nil
	}
	privacy := ` and c.privacy = 'public'`
	if includePrivate {
		privacy = ``
	}
	items, err = db.Collect(ctx, s.pool, func(row pgx.CollectableRow) (ProfileGame, error) {
		var item ProfileGame
		err := item.scan(row, &item.LastClippedAt)
		return item, err
	},
		`select `+RefColumns+`, count(c.id)::int,
			max(coalesce(c.published_at, c.created_at)) as last_clipped_at
		 from clip c
		 join "user" u on u.id = c.author_id
		 join game g on g.id = c.game_id
		 where c.author_id = $1 and c.status = 'ready' and u.disabled_at is null`+privacy+`
		 group by g.id
		 order by last_clipped_at desc, g.name asc, g.id asc
		 offset $2 limit $3`,
		userID, offset, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("list user games: %w", err)
	}
	if len(items) > limit {
		return items[:limit], true, nil
	}
	return items, false, nil
}

// Admin counts include every attached clip regardless of status or privacy.
const adminGameSelect = `select ` + RefColumns + `, count(c.id)::int
	from game g left join clip c on c.game_id = g.id`

// ListAdmin lists custom games first, then by name and ID.
func (s *Service) ListAdmin(ctx context.Context) ([]ListItem, error) {
	items, err := db.Collect(ctx, s.pool, ScanListItem, adminGameSelect+`
		group by g.id order by g.source = 'custom' desc, g.name asc, g.id asc`)
	if err != nil {
		return nil, fmt.Errorf("list admin games: %w", err)
	}
	return items, nil
}

// AdminGame is one game as the admin list shows it, or nil.
func (s *Service) AdminGame(ctx context.Context, gameID string) (*ListItem, error) {
	if !httpx.IsUUID(gameID) {
		return nil, nil
	}
	var item ListItem
	err := item.scan(s.pool.QueryRow(ctx, adminGameSelect+` where g.id = $1 group by g.id`, gameID))
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load admin game: %w", err)
	}
	return &item, nil
}

// ArtworkSource verifies the game exists before an upload or URL fetch.
// Games created locally have no SteamGridDB ID.
func (s *Service) ArtworkSource(ctx context.Context, gameID string) (*int32, error) {
	var id *int32
	err := s.pool.QueryRow(ctx, `select steamgriddb_id from game where id = $1`, gameID).Scan(&id)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("Unknown game")
	}
	if err != nil {
		return nil, fmt.Errorf("load game artwork source: %w", err)
	}
	return id, nil
}
