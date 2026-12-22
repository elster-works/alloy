package clips

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/elster-works/funkbild/server/internal/cursor"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// MediaKind narrows a listing to one media kind; MediaAll adds nothing.
func MediaKind(w *Where, media string) {
	switch media {
	case MediaAll, "":
	case MediaVideo:
		w.And("c.media_kind = 'video'")
	case MediaImage:
		w.And("c.media_kind = 'image'")
	default:
		w.And("c.media_kind = " + w.Arg(media))
	}
}

// PublicListing adds the conditions every discovery surface (feed, search,
// tags, chips) shares: ready, public, by an enabled author, of the given
// media kind. "unlisted" is link-only and never satisfies it. The status
// and privacy values are literals so the planner can match the partial
// indexes built on them.
func PublicListing(w *Where, media string) {
	MediaKind(w, media)
	w.And("c.status = 'ready'")
	w.And("c.privacy = 'public'")
	w.And("u.disabled_at is null")
}

// InGame restricts a listing to clips of the game with this slug. It
// compares c.game_id with the slug's id rather than filtering the joined
// g.slug, so the planner can use the listing indexes that lead with
// game_id. An unknown slug yields null, which matches no clip, and clips
// without a game never match.
func InGame(w *Where, slug string) {
	w.And("c.game_id = (select gg.id from game gg where gg.slug = " + w.Arg(slug) + ")")
}

// LoginBackdrop is the thumbnail reference shown on the sign-in page.
type LoginBackdrop struct {
	ID           string `json:"id"`
	ThumbVersion string `json:"thumbVersion"`
}

// LoginBackdrops samples up to 32 recent public clips and screenshots with a
// thumbnail. Selecting from the newest 256 candidates uses the partial recent
// index instead of scanning and sorting the entire clip table with random().
func (s *Store) LoginBackdrops(ctx context.Context) ([]LoginBackdrop, error) {
	var w Where
	PublicListing(&w, MediaAll)
	w.And("c.thumb_key is not null")
	var items []LoginBackdrop
	var id, thumbKey string
	err := db.ForEach(ctx, s.q, []any{&id, &thumbKey}, func() {
		items = append(items, LoginBackdrop{ID: id, ThumbVersion: AssetVersion(thumbKey)})
	}, `select c.id::text, c.thumb_key from clip c join "user" u on u.id = c.author_id
		where `+w.SQL()+` order by c.published_at desc nulls last, c.id limit 256`, w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("pick login backdrops: %w", err)
	}
	rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	if len(items) > 32 {
		items = items[:32]
	}
	return items, nil
}

// HasTag restricts a listing to clips carrying the hashtag, through the
// indexed clip_tag table rather than a text scan. The tag is canonicalized,
// so "#Ace" and "ace" are the same; one with nothing usable left matches
// nothing.
func HasTag(w *Where, tag string) {
	normalized := SanitizeTag(tag)
	if normalized == "" {
		w.And("false")
		return
	}
	w.And("exists (select 1 from clip_tag t where t.clip_id = c.id and t.tag = " + w.Arg(normalized) + ")")
}

// TagMaxLength is the longest a hashtag may be, in UTF-16 code units, after
// sanitizing.
const TagMaxLength = 50

// TagsMax is the most hashtags one clip may carry.
const TagsMax = 10

// SanitizeTag canonicalizes a raw hashtag into its stored form: leading "#"
// dropped, anything but letters, numbers and "_" removed, lowercased, and
// truncated to TagMaxLength. It returns "" when nothing usable remains.
func SanitizeTag(value string) string {
	value = strings.TrimLeft(value, "#")
	var b strings.Builder
	units := 0
	for _, r := range strings.ToLower(strings.Map(func(r rune) rune {
		if r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, value)) {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if units+n > TagMaxLength {
			break
		}
		units += n
		b.WriteRune(r)
	}
	return b.String()
}

// NormalizeTags sanitizes, de-duplicates and caps raw hashtags into the list
// stored on a clip, keeping the order of first appearance.
func NormalizeTags(values []string) []string {
	tags := make([]string, 0, min(len(values), TagsMax))
	for _, value := range values {
		tag := SanitizeTag(value)
		if tag == "" || slices.Contains(tags, tag) {
			continue
		}
		tags = append(tags, tag)
		if len(tags) >= TagsMax {
			break
		}
	}
	return tags
}

// ListingTime is a clip's position in profile listings: its publish stamp,
// or its upload time for owner uploads that were never published.
const ListingTime = "coalesce(c.published_at, c.created_at)"

// Profile listing orders (the sort parameter of listUserClips).
const (
	ProfileSortRecent = "recent"
	ProfileSortOldest = "oldest"
	ProfileSortViews  = "views"
)

// Sort is a keyset-paged listing order.
type Sort string

const (
	// SortRecent is publishedAt desc, then id asc.
	SortRecent Sort = "recent"
	// SortTop is all-time viewCount desc, then publishedAt desc, then id asc.
	SortTop Sort = "top"
)

// Profile cursors are distinct even when the public sort name is the same.
// Unpublished uploads participate in the profile order only.
const (
	profileRecent Sort = "profile:recent"
	profileOldest Sort = "profile:oldest"
	profileViews  Sort = "profile:views"
)

func (s Sort) profile() bool {
	return s == profileRecent || s == profileOldest || s == profileViews
}

func (s Sort) byViews() bool { return s == SortTop || s == profileViews }

// OrderBy returns the ORDER BY list of a sort. Public listings always have a
// publish stamp and view_count is not null, so the NULLS placement never
// changes the result; it is chosen to match the indexes each order uses.
func (s Sort) OrderBy() string {
	switch s {
	case profileOldest:
		return ListingTime + " asc, c.id"
	case profileRecent:
		return ListingTime + " desc, c.id"
	case profileViews:
		return "c.view_count desc, " + ListingTime + " desc, c.id"
	case SortTop:
		return "c.view_count desc nulls last, c.published_at desc nulls last, c.id"
	}
	return "c.published_at desc, c.id"
}

// ListCursor is the position after the last row of a keyset page.
type ListCursor struct {
	Sort      Sort
	ListedAt  time.Time
	ID        string
	ViewCount int64 // Only for view-count orders.
}

type listCursorPayload struct {
	V           int    `json:"v"`
	Sort        Sort   `json:"sort"`
	PublishedAt string `json:"publishedAt,omitempty"`
	ListedAt    string `json:"listedAt,omitempty"`
	ID          string `json:"id"`
	ViewCount   *int64 `json:"viewCount,omitempty"`
}

// ParseListCursor decodes a cursor for sort. An empty raw value is the first
// page (nil, nil). A malformed cursor, or one minted for the other sort, is
// httpx.InvalidCursor().
func ParseListCursor(raw string, sort Sort) (*ListCursor, error) {
	if raw == "" {
		return nil, nil
	}
	fields, err := cursor.Decode(raw)
	if err != nil {
		return nil, err
	}
	if err := fields.IntEquals("v", 1); err != nil {
		return nil, err
	}
	gotSort, err := fields.String("sort")
	if err != nil || Sort(gotSort) != sort {
		return nil, httpx.InvalidCursor()
	}
	stamp := "publishedAt"
	if sort.profile() {
		stamp = "listedAt"
	}
	listedAt, err := fields.Time(stamp)
	if err != nil {
		return nil, err
	}
	id, err := fields.String("id")
	if err != nil || !httpx.IsUUID(id) {
		return nil, httpx.InvalidCursor()
	}
	out := &ListCursor{Sort: sort, ListedAt: listedAt, ID: id}
	if sort.byViews() {
		if out.ViewCount, err = fields.NonNegativeInt("viewCount"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Encode returns the opaque cursor.
func (c *ListCursor) Encode() string {
	payload := listCursorPayload{V: 1, Sort: c.Sort, ID: c.ID}
	// Preserve the full database sort key even though public dates use milliseconds.
	stamp := c.ListedAt.UTC().Format(time.RFC3339Nano)
	if c.Sort.profile() {
		payload.ListedAt = stamp
	} else {
		payload.PublishedAt = stamp
	}
	if c.Sort.byViews() {
		viewCount := c.ViewCount
		payload.ViewCount = &viewCount
	}
	return cursor.Encode(payload)
}

// apply resumes after the exact sort tuple, even if its row has gone.
//
// The leading column's bound (view_count <= v, or stamp <= t, >= t when
// oldest first) is implied by the OR after it, and is added for the
// planner: an OR is only a filter, read from the start of the index, while
// the plain bound is an index condition that starts the scan at the cursor.
func (c *ListCursor) apply(q *Query) {
	if c == nil {
		return
	}
	w := &q.Where
	column, op, bound := "c.published_at", " < ", " <= "
	if c.Sort.profile() {
		column = ListingTime
	}
	if c.Sort == profileOldest {
		op, bound = " > ", " >= "
	}
	stamp := w.Arg(c.ListedAt)
	afterTime := column + op + stamp + " or (" + column + " = " + stamp + " and c.id > " + w.Arg(c.ID) + "::uuid)"
	if c.Sort.byViews() {
		views := w.Arg(c.ViewCount)
		w.And("c.view_count <= " + views)
		w.And("c.view_count < " + views + " or (c.view_count = " + views + " and (" + afterTime + "))")
		return
	}
	w.And(column + bound + stamp)
	w.And(afterTime)
}

func cursorAfter(clip *Clip, sort Sort) string {
	stamp := clip.PublishedAt
	if stamp == nil {
		if !sort.profile() {
			return ""
		}
		stamp = &clip.CreatedAt
	}
	c := ListCursor{Sort: sort, ListedAt: time.Time(*stamp), ID: clip.ID}
	if sort.byViews() {
		c.ViewCount = int64(clip.ViewCount)
	}
	return c.Encode()
}

// ListProfilePage includes unpublished uploads, ordered by creation time
// until they have a publication time.
func (s *Store) ListProfilePage(ctx context.Context, where Where, order, rawCursor string, limit int) (httpx.Page[Clip], error) {
	sort := profileRecent
	switch order {
	case ProfileSortOldest:
		sort = profileOldest
	case ProfileSortViews:
		sort = profileViews
	}
	return s.ListPage(ctx, where, sort, rawCursor, limit)
}

// ListPage runs a keyset-paged listing: where (already holding the caller's
// filters, e.g. PublicListing) plus the cursor's predicate, ordered by sort,
// one page of limit clips. rawCursor is the client's cursor ("" for the
// first page); a bad one is httpx.InvalidCursor(). The feed and tag pages
// use it.
func (s *Store) ListPage(ctx context.Context, where Where, sort Sort, rawCursor string, limit int) (httpx.Page[Clip], error) {
	after, err := ParseListCursor(rawCursor, sort)
	if err != nil {
		return httpx.Page[Clip]{}, err
	}
	q := Query{Where: where.Clone(), OrderBy: sort.OrderBy(), Limit: limit + 1}
	after.apply(&q)
	rows, err := s.List(ctx, &q)
	if err != nil {
		return httpx.Page[Clip]{}, err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = cursorAfter(&rows[len(rows)-1], sort)
	}
	return httpx.NewPage(rows, next), nil
}
