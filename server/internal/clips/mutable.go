package clips

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// MutationRule limits a change to the author and optionally admins.
// An empty Statuses list accepts any clip state.
type MutationRule struct {
	AllowAdmin bool
	Statuses   []string
}

// Mutable holds the clip data used to authorize and prepare a change.
// Writes still guard against concurrent edits and media runs.
type Mutable struct {
	ID                string
	AuthorID          string
	Status            string
	Privacy           string
	MediaKind         string
	SourceKey         *string
	SourceContentType *string
	SourceSizeBytes   *int64
	DurationMs        int64
	TrimStartMs       *int64
	TrimEndMs         *int64
	HasCut            bool
	HasFailure        bool
	Encoding          bool
	UploadCleanupAt   *time.Time
}

// LoadMutable checks ownership before status so unrelated accounts cannot
// distinguish processing clips from ready ones.
func LoadMutable(ctx context.Context, q db.Querier, clipID string, viewer *auth.User, rule MutationRule) (*Mutable, error) {
	var c Mutable
	err := q.QueryRow(ctx, `
		select id, author_id, status, privacy, media_kind, source_key, source_content_type,
			source_size_bytes, coalesce(source_duration_ms, duration_ms, 0), trim_start_ms,
			trim_end_ms, cut_key is not null, failure_reason is not null,
			encode_run_id is not null, upload_cleanup_at
		from clip where id = $1`, clipID,
	).Scan(&c.ID, &c.AuthorID, &c.Status, &c.Privacy, &c.MediaKind, &c.SourceKey, &c.SourceContentType,
		&c.SourceSizeBytes, &c.DurationMs, &c.TrimStartMs, &c.TrimEndMs, &c.HasCut, &c.HasFailure,
		&c.Encoding, &c.UploadCleanupAt)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("load clip %s: %w", clipID, err)
	}
	if c.AuthorID != viewer.ID && !(rule.AllowAdmin && viewer.HasPerm(auth.PermClipsModerate)) {
		return nil, httpx.Forbidden()
	}
	if len(rule.Statuses) > 0 && !slices.Contains(rule.Statuses, c.Status) {
		return nil, httpx.Conflict("Clip is already " + c.Status).WithCode("clip_state_conflict")
	}
	return &c, nil
}

// VideoSource returns the stored source and its untrimmed duration for
// operations whose timestamps are in source time.
func (c *Mutable) VideoSource() (string, int64, error) {
	switch {
	case c.MediaKind == MediaImage:
		return "", 0, httpx.BadRequest("This operation requires a video")
	case c.SourceKey == nil:
		return "", 0, httpx.BadRequest("Clip has no source media")
	case c.DurationMs <= 0:
		return "", 0, httpx.BadRequest("Clip duration is unknown")
	}
	return *c.SourceKey, c.DurationMs, nil
}

// LoadUpdated returns the clip for the owner's response after a change.
func LoadUpdated(ctx context.Context, q db.Querier, clipID string) (*Clip, error) {
	c, err := Load(ctx, q, clipID)
	if err == nil && c == nil {
		return nil, httpx.Internal(errors.New("clip update did not persist"))
	}
	return c, err
}

// ProcessingConflict reports an edit blocked by a media run.
func ProcessingConflict() *httpx.Error {
	return httpx.Conflict("Clip is already processing").WithCode("clip_busy")
}
