package clips

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Store reads clips. It is safe for concurrent use.
type Store struct {
	q db.Querier
}

// NewStore builds a store on q, normally the process pool.
func NewStore(q db.Querier) *Store { return &Store{q: q} }

// clipColumns selects everything a Clip is built from, qualified with the
// aliases of clipFrom, in the order decodeClip reads them. Tags and
// renditions are scalar subqueries in the select list rather than lateral
// joins: Postgres postpones such costly output expressions past ORDER BY ...
// LIMIT, so a page only aggregates the rows it returns even when the order
// needs a sort. Each rendition is one record, with name as a total
// tie-break. The game columns follow games.Ref in decoder order.
const clipColumns = `c.media_kind, c.id, c.author_id, c.title, c.description, c.game, c.game_id,
	c.privacy, c.source_key, c.source_content_type, c.source_video_codec, c.source_audio_codec,
	c.source_codecs, c.source_size_bytes, c.source_duration_ms, c.waveform_key, c.cut_key, c.cut_codecs, c.source_hdr is true,
	c.duration_ms, c.width, c.height, c.thumb_key, c.thumb_blur_hash, c.view_count,
	c.trim_start_ms, c.trim_end_ms, c.status,
	(c.encode_request_id is not null or c.encode_run_id is not null),
	c.encode_progress, c.encode_stage, c.encode_tier, c.encode_tier_index, c.encode_tier_count,
	c.failure_reason, c.created_at, c.published_at, c.updated_at,
	u.username, u.display_name, u.image, u.disabled_at is not null,
	g.id, g.steamgriddb_id, g.source, g.name, g.slug, g.release_date,
	g.hero_url, g.hero_blur_hash, g.grid_url, g.grid_blur_hash, g.logo_url, g.icon_url,
	array(select t.tag from clip_tag t where t.clip_id = c.id order by t.tag),
	array(select row(r.name, r.height, r.width, r.fps, r.storage_key, r.codecs)
		from clip_rendition r where r.clip_id = c.id order by r.height desc, r.fps desc, r.name)`

// Only single-clip reads select mentions.
const mentionColumns = `array(select row(mu.id, mu.username, mu.display_name, mu.image)
	from clip_mention m join "user" mu on mu.id = m.mentioned_user_id
	where m.clip_id = c.id order by mu.username)`

// clipFrom is the FROM clause every clip read shares. Listing conditions and
// orders refer to its aliases: c (clip), u (author), g (game).
const clipFrom = `from clip c
	join "user" u on u.id = c.author_id
	left join game g on g.id = c.game_id`

var (
	thumbnailKey = "thumbnail"
	mp4Type      = "video/mp4"
)

// decodeClip reads the current row of clipColumns, then mentionColumns
// when withMentions.
func decodeClip(r *rowReader, withMentions bool) Clip {
	c := Clip{
		MediaKind:   r.text(),
		ID:          r.uuid(),
		AuthorID:    r.uuid(),
		Title:       r.text(),
		Description: r.textPtr(),
		Game:        r.textPtr(),
		GameID:      r.uuidPtr(),
		Privacy:     r.text(),
	}
	sourceKey := r.textBytes()
	c.SourceContentType = r.textPtr()
	c.SourceVideoCodec = r.textPtr()
	c.SourceAudioCodec = r.textPtr()
	c.SourceCodecs = r.textPtr()
	c.SourceSizeBytes = r.int8Ptr()
	c.SourceDurationMs = r.int4Ptr()
	c.WaveformVersion = r.versionPtr(r.textBytes())
	cutKey := r.textBytes()
	cutCodecs := r.textPtr()
	sourceHDR := r.bool()
	c.DurationMs = r.int4Ptr()
	c.Width = r.int4Ptr()
	c.Height = r.int4Ptr()
	thumbKey := r.textBytes()
	thumbBlurHash := r.textPtr()
	c.ViewCount = r.int4()
	c.TrimStartMs = r.int4Ptr()
	c.TrimEndMs = r.int4Ptr()
	c.Status = r.text()
	c.EncodeActive = r.bool()
	c.EncodeProgress = r.int4()
	c.EncodeStage = r.textPtr()
	c.EncodeTier = r.textPtr()
	c.EncodeTierIndex = r.int4Ptr()
	c.EncodeTierCount = r.int4Ptr()
	c.FailureReason = r.textPtr()
	c.CreatedAt = httpx.Time(r.timestamptz())
	c.PublishedAt = r.timestamptzPtr()
	c.UpdatedAt = httpx.Time(r.timestamptz())
	c.AuthorUsername = r.text()
	c.AuthorDisplayName = r.textPtr()
	c.AuthorImage = r.textPtr()
	c.authorDisabled = r.bool()
	// The foreign key sets game_id to null when a game is deleted, and the
	// join reads the same snapshot, so a set game_id always finds its row
	// here.
	c.GameRef = r.gameRef()
	c.Tags = r.textArray()
	c.Renditions = r.renditions()
	if withMentions {
		mentions := r.mentions()
		c.Mentions = &mentions
	}
	// The playback version derives from the storage key, so it changes
	// exactly when a republish (trim, remux) swaps the bytes.
	if cutKey != nil {
		c.PlaybackCodecs = cutCodecs
		c.PlaybackContentType = &mp4Type
		c.SourceVersion = r.versionPtr(cutKey)
	} else {
		c.PlaybackHDR = sourceHDR
		c.PlaybackCodecs = c.SourceCodecs
		c.PlaybackContentType = c.SourceContentType
		c.SourceVersion = r.versionPtr(sourceKey)
	}
	if thumbKey != nil {
		c.ThumbKey = &thumbnailKey
		c.ThumbVersion = r.versionPtr(thumbKey)
		c.ThumbBlurHash = blurhash.Normalize(thumbBlurHash)
	}
	return c
}

// Load reads one clip with its mentions, without any access check: for
// responses to the clip's owner after a change, or code that has already
// decided access. It returns nil when the clip does not exist. q may be a
// transaction.
func Load(ctx context.Context, q db.Querier, clipID string) (*Clip, error) {
	if !httpx.IsUUID(clipID) {
		return nil, nil
	}
	return loadByID(ctx, q, clipID, `select `+clipColumns+`, `+mentionColumns+` `+clipFrom+` where c.id = $1`,
		func(r *rowReader) *Clip {
			c := decodeClip(r, true)
			return &c
		})
}

// loadByID reads one binary row, returning nil for a missing clip.
func loadByID[T any](ctx context.Context, q db.Querier, id, sql string, decode func(*rowReader) *T) (*T, error) {
	rows, err := q.Query(ctx, sql, binaryResults, id)
	if err != nil {
		return nil, fmt.Errorf("load clip %s: %w", id, err)
	}
	item, err := pgx.CollectOneRow(rows, readRows(1, decode))
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load clip %s: %w", id, err)
	}
	return item, nil
}

// Get reads one clip with its mentions as viewer (nil when signed out) may
// see it under policy, in one query. A missing or hidden clip is a 404
// *httpx.Error. getClip uses PolicyMetadata.
func (s *Store) Get(ctx context.Context, clipID string, viewer *auth.User, policy Policy) (*Clip, Decision, error) {
	c, err := Load(ctx, s.q, clipID)
	if err != nil {
		return nil, Decision{}, err
	}
	if c == nil {
		return nil, Decision{}, httpx.NotFound()
	}
	decision, err := Evaluate(policy, viewer, c.subject())
	if err != nil {
		return nil, Decision{}, err
	}
	return c, decision, nil
}

// Where is a conjunction of SQL conditions over the aliases c, u and g (and
// any the query adds), with their positional arguments. Conditions refer to
// arguments through placeholders that Arg returns:
//
//	var w clips.Where
//	w.And("c.game_id = " + w.Arg(gameID))
type Where struct {
	conds []string
	args  []any
}

// Arg appends an argument and returns its placeholder ("$3").
func (w *Where) Arg(value any) string {
	w.args = append(w.args, value)
	return "$" + strconv.Itoa(len(w.args))
}

// And adds a condition.
func (w *Where) And(cond string) { w.conds = append(w.conds, cond) }

// SQL is the conditions joined with "and", or "true" when there are none.
func (w *Where) SQL() string {
	if len(w.conds) == 0 {
		return "true"
	}
	return "(" + strings.Join(w.conds, ") and (") + ")"
}

// Args returns the arguments in placeholder order.
func (w *Where) Args() []any { return w.args }

// Clone returns an independent copy, so a caller can reuse a base set of
// conditions for several queries.
func (w Where) Clone() Where {
	return Where{conds: append([]string(nil), w.conds...), args: append([]any(nil), w.args...)}
}

// Query is a clip listing: which clips, in what order, how many.
type Query struct {
	Where Where
	// OrderBy is the ORDER BY list, without the keywords. It must end in a
	// unique tie-break (c.id) for keyset paging to be stable.
	OrderBy string
	// Limit caps the rows; 0 means no limit.
	Limit int
}

func (q *Query) sql() string {
	var b strings.Builder
	b.Grow(len(clipColumns) + 1024)
	b.WriteString("select ")
	b.WriteString(clipColumns)
	b.WriteByte('\n')
	b.WriteString(clipFrom)
	b.WriteString("\nwhere ")
	b.WriteString(q.Where.SQL())
	if q.OrderBy != "" {
		b.WriteString("\norder by ")
		b.WriteString(q.OrderBy)
	}
	// The limit is part of the text, not a parameter: a generic plan assumes
	// a bound LIMIT keeps a tenth of the rows, which turns the tag listing
	// into a walk of the whole view-count index probing each clip's tags.
	// db.Open caps the statement cache that the page sizes multiply.
	if q.Limit > 0 {
		b.WriteString("\nlimit ")
		b.WriteString(strconv.Itoa(q.Limit))
	}
	return b.String()
}

// List runs a listing and returns its clips (without mentions) in order.
// The whole page is one statement.
func (s *Store) List(ctx context.Context, q *Query) ([]Clip, error) {
	args := make([]any, 0, 1+len(q.Where.args))
	args = append(append(args, binaryResults), q.Where.args...)
	rows, err := s.q.Query(ctx, q.sql(), args...)
	if err != nil {
		return nil, fmt.Errorf("list clips: %w", err)
	}
	capacity := q.Limit
	if capacity <= 0 || capacity > 256 {
		capacity = 16
	}
	out, err := pgx.AppendRows(make([]Clip, 0, capacity), rows, readRows(capacity, func(r *rowReader) Clip {
		return decodeClip(r, false)
	}))
	if err != nil {
		return nil, fmt.Errorf("list clips: %w", err)
	}
	return out, nil
}

// ListByIDs returns the clips with these ids, in the order given, skipping
// ids that do not exist. It applies no visibility rule; add conditions to
// where (which may be nil) for that.
func (s *Store) ListByIDs(ctx context.Context, ids []string, where *Where) ([]Clip, error) {
	if len(ids) == 0 {
		return []Clip{}, nil
	}
	q := Query{}
	if where != nil {
		q.Where = where.Clone()
	}
	p := q.Where.Arg(ids)
	q.Where.And("c.id = any(" + p + "::uuid[])")
	q.OrderBy = "array_position(" + p + "::uuid[], c.id)"
	return s.List(ctx, &q)
}
