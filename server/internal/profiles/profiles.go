// Package profiles holds the public, read-mostly side of the product: user
// profiles and their listings, user search and blocks, and the discovery
// reads that span clips, games and users (the feed and its chips, hashtags,
// global search).
//
// Every read is one SQL statement where the data allows it. A profile route
// names its user by username, so listings resolve the username inside the
// listing statement rather than with a separate lookup; only an empty
// result costs a second statement, to tell "no such user" from "no clips".
package profiles

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/cursor"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/users"
)

// Service answers the profile and discovery reads. It is safe for
// concurrent use and holds no background work.
type Service struct {
	pool  db.Querier
	clips *clips.Store
	games *games.Service
	log   *slog.Logger
	// steamGridDBBudget is steamGridDBSearchBudget; a test may raise it.
	steamGridDBBudget time.Duration
}

// New uses the same database for profile queries and their clip listings.
func New(pool db.Querier, catalog *games.Service, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		pool: pool, clips: clips.NewStore(pool), games: catalog, log: log.With("scope", "profiles"),
		steamGridDBBudget: steamGridDBSearchBudget,
	}
}

// Counts is the ProfileCounts schema: ready clips split by kind, and the
// distinct games among them (clips without a game not counted).
type Counts struct {
	Clips       int `json:"clips"`
	Screenshots int `json:"screenshots"`
	Games       int `json:"games"`
}

func (c *Counts) scanTargets() []any { return []any{&c.Clips, &c.Screenshots, &c.Games} }

// Profile is the UserProfile schema.
type Profile struct {
	User   users.Public `json:"user"`
	Counts Counts       `json:"counts"`
}

// ViewerState is the ProfileViewer schema.
type ViewerState struct {
	IsSelf      bool `json:"isSelf"`
	IsBlocked   bool `json:"isBlocked"`
	IsBlockedBy bool `json:"isBlockedBy"`
}

// Relationship is the UserRelationship schema.
type Relationship struct {
	Viewer *ViewerState `json:"viewer"`
	Counts *Counts      `json:"counts"`
}

// targetMatch selects the profile owner in "user" u: the username matched
// case-insensitively (the unique index is on lower(username)), disabled
// accounts excluded. %s is the placeholder of the username argument.
const targetMatch = `lower(u.username) = lower(%s) and u.disabled_at is null`

func targetWhere(placeholder string) string { return fmt.Sprintf(targetMatch, placeholder) }

// targetIDSubquery is the profile owner's id as a scalar subquery, which
// Postgres runs once per statement (an InitPlan). Its alias tu leaves u to
// the clip listing's author join.
func targetIDSubquery(placeholder string) string {
	return `(select tu.id from "user" tu where lower(tu.username) = lower(` + placeholder +
		`) and tu.disabled_at is null)`
}

// countsLateral aggregates a user's ready clips. The caller appends further
// conditions (privacy) before closing the parenthesis.
const countsSelect = `select (count(*) filter (where c.media_kind = 'video'))::int as clips,
		(count(*) filter (where c.media_kind = 'image'))::int as screenshots,
		count(distinct c.game_id)::int as games
	from clip c
	where c.author_id = u.id and c.status = 'ready'`

// LookupID returns the id of the enabled user named username
// (case-insensitively), or "" when there is none.
func (s *Service) LookupID(ctx context.Context, username string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `select u.id from "user" u where `+targetWhere("$1")+` limit 1`, username).Scan(&id)
	if db.IsNoRows(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("look up user %q: %w", username, err)
	}
	return id, nil
}

// Profile returns the public profile of username with its public counts,
// the same for every viewer, in one statement. A missing or disabled
// account is a 404 *httpx.Error.
func (s *Service) Profile(ctx context.Context, username string) (*Profile, error) {
	var p Profile
	err := s.pool.QueryRow(ctx,
		`select `+users.PublicColumns+`, k.clips, k.screenshots, k.games
		 from "user" u
		 cross join lateral (`+countsSelect+` and c.privacy = 'public') k
		 where `+targetWhere("$1")+`
		 limit 1`, username,
	).Scan(append(p.User.ScanTargets(), p.Counts.scanTargets()...)...)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("load profile %q: %w", username, err)
	}
	return &p, nil
}

// Relationship returns the viewer's relation to username. viewer is the
// active signed-in user, or nil: then both halves are null and the only
// work is the existence check. The owner and admins also get counts that
// include private and unlisted ready clips. One statement either way.
func (s *Service) Relationship(ctx context.Context, username string, viewer *auth.User) (*Relationship, error) {
	if viewer == nil {
		id, err := s.LookupID(ctx, username)
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, httpx.NotFound()
		}
		return &Relationship{}, nil
	}
	var (
		targetID              string
		blocked, blockedBy    bool
		counts                Counts
		privileged            = viewer.HasPerm(auth.PermClipsModerate)
		viewerID              = viewer.ID
		restrictedCountsQuery = countsSelect + ` and ($3 or u.id = $2::uuid)`
	)
	// The privilege test inside the lateral subquery refers only to the
	// outer row and parameters, so Postgres turns it into a one-time filter:
	// the clip scan does not run at all for an ordinary viewer.
	err := s.pool.QueryRow(ctx,
		`select u.id,
			exists (select 1 from block b where b.blocker_id = $2::uuid and b.blocked_id = u.id),
			exists (select 1 from block b where b.blocker_id = u.id and b.blocked_id = $2::uuid),
			k.clips, k.screenshots, k.games
		 from "user" u
		 cross join lateral (`+restrictedCountsQuery+`) k
		 where `+targetWhere("$1")+`
		 limit 1`, username, viewerID, privileged,
	).Scan(append([]any{&targetID, &blocked, &blockedBy}, counts.scanTargets()...)...)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("load relationship to %q: %w", username, err)
	}
	isSelf := targetID == viewerID
	rel := &Relationship{Viewer: &ViewerState{IsSelf: isSelf}}
	if !isSelf {
		rel.Viewer.IsBlocked, rel.Viewer.IsBlockedBy = blocked, blockedBy
	}
	if isSelf || privileged {
		rel.Counts = &counts
	}
	return rel, nil
}

// ListUsers is the username autocomplete (listUsers): enabled users whose
// username contains q (already trimmed) case-insensitively, by username, at
// most limit. A signed-in viewer (viewerID not "") is left out, and so is
// everyone on either side of a block with them.
func (s *Service) ListUsers(ctx context.Context, q string, limit int, viewerID string) ([]users.Summary, error) {
	query := `select ` + users.SummaryColumns + ` from "user" u
		where u.username ilike $1 and u.disabled_at is null`
	args := []any{"%" + games.EscapeLike(q) + "%", limit}
	if viewerID != "" {
		query += ` and u.id <> $3::uuid
			and not exists (select 1 from block b
				where (b.blocker_id = $3::uuid and b.blocked_id = u.id)
				   or (b.blocker_id = u.id and b.blocked_id = $3::uuid))`
		args = append(args, viewerID)
	}
	query += ` order by u.username limit $2`
	out, err := db.Collect(ctx, s.pool, db.Scan((*users.Summary).ScanTargets), query, args...)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	return out, nil
}

// ErrCannotBlockSelf is the 400 for a viewer blocking themself.
func ErrCannotBlockSelf() *httpx.Error {
	return httpx.BadRequest("You can't block yourself.").WithCode("cannot_block_self")
}

// Block records that viewerID blocks username. Blocking an already
// blocked user changes nothing. A missing target is a 404, the viewer's own
// name a 400 cannot_block_self, both *httpx.Error. One statement.
func (s *Service) Block(ctx context.Context, viewerID, username string) error {
	var targetID string
	err := s.pool.QueryRow(ctx,
		`with target as (
			select u.id from "user" u where `+targetWhere("$2")+` limit 1
		 ), inserted as (
			insert into block (blocker_id, blocked_id)
			select $1::uuid, t.id from target t where t.id <> $1::uuid
			on conflict (blocker_id, blocked_id) do nothing
		 )
		 select t.id from target t`, viewerID, username,
	).Scan(&targetID)
	if db.IsNoRows(err) {
		return httpx.NotFound()
	}
	if err != nil {
		return fmt.Errorf("block %q: %w", username, err)
	}
	if targetID == viewerID {
		return ErrCannotBlockSelf()
	}
	return nil
}

// Unblock removes viewerID's block on username, succeeding when there is
// none (the viewer's own name included). A missing target is a 404
// *httpx.Error. One statement.
func (s *Service) Unblock(ctx context.Context, viewerID, username string) error {
	var found bool
	err := s.pool.QueryRow(ctx,
		`with target as (
			select u.id from "user" u where `+targetWhere("$2")+` limit 1
		 ), deleted as (
			delete from block b using target t
			where b.blocker_id = $1::uuid and b.blocked_id = t.id
		 )
		 select exists (select 1 from target)`, viewerID, username,
	).Scan(&found)
	if err != nil {
		return fmt.Errorf("unblock %q: %w", username, err)
	}
	if !found {
		return httpx.NotFound()
	}
	return nil
}

// Profile listing tabs (the tab parameter of listUserClips).
const (
	TabAll    = "all"
	TabTagged = "tagged"
)

// ClipListOptions are the parameters of a profile media listing.
type ClipListOptions struct {
	Tab   string // TabAll or TabTagged
	Media string // clips.MediaAll, MediaVideo or MediaImage
	Sort  string // clips.ProfileSort*
	// Game narrows to the game with this slug; "" for every game.
	Game   string
	Cursor string
	Limit  int
}

// ListUserClips is a profile's media grid. viewer is the active signed-in
// user, or nil.
//
// TabAll lists clips the user authored: ready public ones for everyone,
// plus private, unlisted and not-yet-ready uploads for the owner and
// admins. TabTagged lists ready clips mentioning the user by enabled
// authors, public ones only except for admins; being tagged grants no extra
// visibility. Blocks are not applied.
//
// A missing or disabled user is a 404 *httpx.Error. The page is one
// statement; an empty page costs a second one to tell the two apart.
func (s *Service) ListUserClips(ctx context.Context, username string, viewer *auth.User, opts ClipListOptions) (httpx.Page[clips.Clip], error) {
	var w clips.Where
	target := targetIDSubquery(w.Arg(username))
	isAdmin := viewer != nil && viewer.HasPerm(auth.PermClipsModerate)
	if opts.Tab == TabTagged {
		// Driven from the mention index: the user's mentions are few next to
		// the clips table.
		w.And("c.id in (select m.clip_id from clip_mention m where m.mentioned_user_id = " + target + ")")
		w.And("c.status = 'ready'")
		if !isAdmin {
			w.And("c.privacy = 'public'")
		}
	} else {
		w.And("c.author_id = " + target)
		switch {
		case isAdmin:
			w.And("c.status in ('pending', 'processing', 'ready', 'failed')")
		case viewer != nil:
			// author_id is the profile owner here, so comparing it with the
			// viewer is the ownership test, without resolving the owner first.
			w.And("(c.author_id = " + w.Arg(viewer.ID) + "::uuid and c.status in ('pending', 'processing', 'ready', 'failed'))" +
				" or (c.status = 'ready' and c.privacy = 'public')")
		default:
			w.And("c.status = 'ready'")
			w.And("c.privacy = 'public'")
		}
	}
	w.And("u.disabled_at is null")
	clips.MediaKind(&w, opts.Media)
	if opts.Game != "" {
		clips.InGame(&w, opts.Game)
	}

	page, err := s.clips.ListProfilePage(ctx, w, opts.Sort, opts.Cursor, opts.Limit)
	if err != nil {
		return page, err
	}
	if len(page.Items) == 0 {
		id, err := s.LookupID(ctx, username)
		if err != nil {
			return page, err
		}
		if id == "" {
			return page, httpx.NotFound()
		}
	}
	return page, nil
}

// ListUserGames lists the games username has ready clips in, with counts
// and the latest listing time; the owner and admins also count private and
// unlisted clips. rawCursor is an offset cursor. A missing or disabled user
// is a 404 *httpx.Error. Two statements: the lookup, then the listing.
func (s *Service) ListUserGames(ctx context.Context, username string, viewer *auth.User, rawCursor string, limit int) (httpx.Page[games.ProfileGame], error) {
	offset, err := cursor.DecodeOffset(rawCursor)
	if err != nil {
		return httpx.Page[games.ProfileGame]{}, err
	}
	id, err := s.LookupID(ctx, username)
	if err != nil {
		return httpx.Page[games.ProfileGame]{}, err
	}
	if id == "" {
		return httpx.Page[games.ProfileGame]{}, httpx.NotFound()
	}
	includePrivate := viewer != nil && (viewer.HasPerm(auth.PermClipsModerate) || viewer.ID == id)
	items, more, err := s.games.UserGames(ctx, id, includePrivate, offset, limit)
	if err != nil {
		return httpx.Page[games.ProfileGame]{}, err
	}
	next := ""
	if more {
		next = cursor.EncodeOffset(offset + limit)
	}
	return httpx.NewPage(items, next), nil
}
