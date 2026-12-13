package uploads

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/storage"
)

// Field limits of the clip metadata.
const (
	TitleMaxLength       = 100
	DescriptionMaxLength = 2000
	clipDimensionMax     = 32_768
	maxSafeInteger       = 1<<53 - 1
)

// InitiateRequest is the createClip body as sent. Every field is an
// Optional so an explicit null, which no field allows except gameId, is
// told apart from an absent field.
type InitiateRequest struct {
	ClientClipID     httpx.Optional[string]   `json:"clientClipId"`
	ContentType      httpx.Optional[string]   `json:"contentType"`
	SizeBytes        httpx.Optional[int64]    `json:"sizeBytes"`
	Title            httpx.Optional[string]   `json:"title"`
	Description      httpx.Optional[string]   `json:"description"`
	GameID           httpx.Optional[string]   `json:"gameId"`
	Privacy          httpx.Optional[string]   `json:"privacy"`
	MentionedUserIDs httpx.Optional[[]string] `json:"mentionedUserIds"`
	Tags             httpx.Optional[[]string] `json:"tags"`
	Width            httpx.Optional[int64]    `json:"width"`
	Height           httpx.Optional[int64]    `json:"height"`
	DurationMs       httpx.Optional[int64]    `json:"durationMs"`
	TrimStartMs      httpx.Optional[int64]    `json:"trimStartMs"`
	TrimEndMs        httpx.Optional[int64]    `json:"trimEndMs"`
}

// Initiate is a validated createClip body.
type Initiate struct {
	// ClientClipID is the lowercased client id, or "" for a server id.
	ClientClipID string
	ContentType  string
	SizeBytes    int64
	Title        string
	// Description is nil for none (absent or blank).
	Description      *string
	GameID           *string
	Privacy          string
	MentionedUserIDs []string
	// Tags are raw; they are canonicalized when stored.
	Tags        []string
	Width       *int64
	Height      *int64
	DurationMs  *int64
	TrimStartMs *int64
	TrimEndMs   *int64
}

// IsImage reports whether the upload is a screenshot.
func (in *Initiate) IsImage() bool { return strings.HasPrefix(in.ContentType, "image/") }

// Validate checks the body against the createClip rules. The cross-field
// rules (screenshot limits, trims) run only once every field is valid on
// its own. limits are read at request time so an admin change applies
// without a restart.
func (r *InitiateRequest) Validate(limits config.UploadLimits) (*Initiate, error) {
	v := httpx.NewValidator("request body")
	out := &Initiate{Privacy: clips.PrivacyPublic}

	if r.ClientClipID.Set {
		if v.Check(!r.ClientClipID.Null && httpx.IsUUID(r.ClientClipID.Value), "clientClipId", "Expected a UUID") {
			out.ClientClipID = strings.ToLower(r.ClientClipID.Value)
		}
	}

	switch {
	case !r.ContentType.Set || r.ContentType.Null:
		v.Add("contentType", "Required")
	case media.SourceExtension(r.ContentType.Value) == "":
		v.Add("contentType", "Must be one of: video/mp4, image/jpeg, image/png, image/webp")
	default:
		out.ContentType = r.ContentType.Value
	}

	switch {
	case !r.SizeBytes.Set || r.SizeBytes.Null:
		v.Add("sizeBytes", "Required")
	case r.SizeBytes.Value < 1 || r.SizeBytes.Value > maxSafeInteger:
		v.Add("sizeBytes", fmt.Sprintf("Must be between 1 and %d", int64(maxSafeInteger)))
	default:
		out.SizeBytes = r.SizeBytes.Value
	}

	if !r.Title.Set || r.Title.Null {
		v.Add("title", "Required")
	} else {
		title := strings.TrimSpace(r.Title.Value)
		if v.Check(title != "", "title", "Must not be empty") &&
			v.Check(httpx.JSLength(title) <= TitleMaxLength, "title", fmt.Sprintf("Must be at most %d characters", TitleMaxLength)) {
			out.Title = title
		}
	}

	if r.Description.Set {
		if r.Description.Null {
			v.Add("description", "Expected string")
		} else {
			description := strings.TrimSpace(r.Description.Value)
			if v.Check(httpx.JSLength(description) <= DescriptionMaxLength, "description", fmt.Sprintf("Must be at most %d characters", DescriptionMaxLength)) && description != "" {
				out.Description = &description
			}
		}
	}

	if r.GameID.Set && !r.GameID.Null {
		if v.Check(httpx.IsUUID(r.GameID.Value), "gameId", "Expected a UUID") {
			id := strings.ToLower(r.GameID.Value)
			out.GameID = &id
		}
	}

	if r.Privacy.Set {
		switch {
		case r.Privacy.Null:
			v.Add("privacy", "Expected string")
		case r.Privacy.Value == clips.PrivacyPublic || r.Privacy.Value == clips.PrivacyUnlisted || r.Privacy.Value == clips.PrivacyPrivate:
			out.Privacy = r.Privacy.Value
		default:
			v.Add("privacy", "Must be one of: public, unlisted, private")
		}
	}

	if r.MentionedUserIDs.Set {
		if r.MentionedUserIDs.Null {
			v.Add("mentionedUserIds", "Expected array")
		}
		for i, id := range r.MentionedUserIDs.Value {
			if v.Check(httpx.IsUUID(id), fmt.Sprintf("mentionedUserIds.%d", i), "Expected a UUID") {
				out.MentionedUserIDs = append(out.MentionedUserIDs, strings.ToLower(id))
			}
		}
	}

	if r.Tags.Set {
		// Tags are canonicalized server-side; this only bounds the request.
		// Each entry allows the leading "#" before sanitizing trims it.
		switch {
		case r.Tags.Null:
			v.Add("tags", "Expected array")
		case len(r.Tags.Value) > clips.TagsMax:
			v.Add("tags", fmt.Sprintf("Must have at most %d entries", clips.TagsMax))
		}
		for i, tag := range r.Tags.Value {
			v.Check(httpx.JSLength(tag) <= clips.TagMaxLength+1, fmt.Sprintf("tags.%d", i), fmt.Sprintf("Must be at most %d characters", clips.TagMaxLength+1))
		}
		out.Tags = r.Tags.Value
	}

	intField := func(field string, value httpx.Optional[int64], low, high int64) *int64 {
		if !value.Set {
			return nil
		}
		if value.Null {
			v.Add(field, "Expected integer")
			return nil
		}
		if value.Value < low || value.Value > high {
			v.Add(field, fmt.Sprintf("Must be between %d and %d", low, high))
			return nil
		}
		n := value.Value
		return &n
	}
	// The timeline fields land in integer columns.
	const int32Max = 1<<31 - 1
	out.Width = intField("width", r.Width, 1, clipDimensionMax)
	out.Height = intField("height", r.Height, 1, clipDimensionMax)
	out.DurationMs = intField("durationMs", r.DurationMs, 1, int32Max)
	out.TrimStartMs = intField("trimStartMs", r.TrimStartMs, 0, int32Max)
	out.TrimEndMs = intField("trimEndMs", r.TrimEndMs, 1, int32Max)

	if err := v.Err(); err != nil {
		return nil, err
	}
	refineInitiate(v, out, limits)
	if err := v.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func refineInitiate(v *httpx.Validator, in *Initiate, limits config.UploadLimits) {
	if in.IsImage() {
		if in.SizeBytes > limits.ScreenshotMaxBytes {
			v.Add("sizeBytes", "Screenshot exceeds "+mib(limits.ScreenshotMaxBytes)+" MiB")
		}
		if in.Width != nil && in.Height != nil && *in.Width**in.Height > limits.ScreenshotMaxPixels {
			v.Add("width", "Image dimensions are too large")
		}
		if in.DurationMs != nil || in.TrimStartMs != nil || in.TrimEndMs != nil {
			v.Add("contentType", "Screenshots cannot contain video timeline fields")
		}
		return
	}
	if in.TrimStartMs == nil && in.TrimEndMs == nil {
		return
	}
	if in.TrimStartMs == nil || in.TrimEndMs == nil {
		v.Add("trimStartMs", "Trim requires both trimStartMs and trimEndMs")
		return
	}
	if in.DurationMs == nil {
		if *in.TrimEndMs-*in.TrimStartMs < clips.TrimMinRangeMs {
			v.Add("trimEndMs", "The trimmed range is too short")
		}
		return
	}
	if resolved := clips.ResolveTrimRange(*in.TrimStartMs, *in.TrimEndMs, *in.DurationMs); resolved.Kind == clips.TrimInvalid {
		v.Add("trimEndMs", resolved.Reason)
	}
}

// InitiateResult is the created clip and its upload ticket.
type InitiateResult struct {
	ClipID         string
	ChunkSizeBytes int64
	ExpiresAt      time.Time
}

var errClipIDConflict = errors.New("clip id conflict")

// Initiate creates a pending clip with its upload ticket for viewerID,
// reserving the declared size against the user's quota.
func (s *Service) Initiate(ctx context.Context, viewerID string, in *Initiate) (*InitiateResult, error) {
	clipID := in.ClientClipID
	if clipID == "" {
		clipID = httpx.NewUUID()
	}
	uploadKey := StagedSourceKey(clipID, in.ContentType, httpx.NewUUID())

	var result *InitiateResult
	active, err := s.withAccountActive(viewerID, func() error {
		return s.WithUploadActivityStopped(ctx, clipID, func() error {
			var err error
			result, err = s.initiate(ctx, viewerID, in, clipID, uploadKey)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, httpx.Conflict("Account deletion is in progress").WithCode("account_deletion_in_progress")
	}
	return result, nil
}

func (s *Service) initiate(ctx context.Context, viewerID string, in *Initiate, clipID, uploadKey string) (*InitiateResult, error) {
	var gameID, gameName *string
	if in.GameID != nil {
		ref, err := s.games.GetByID(ctx, *in.GameID)
		if err != nil {
			return nil, err
		}
		if ref == nil {
			return nil, httpx.BadRequest("Unknown game")
		}
		gameID, gameName = &ref.ID, &ref.Name
	}
	mentionedIDs, err := ResolveMentionIDs(ctx, s.pool, in.MentionedUserIDs, viewerID)
	if err != nil {
		return nil, err
	}

	// The ticket's expiry is whole seconds, as the wire promises.
	expiresAt := time.Unix(time.Now().Unix()+int64(s.config.Limits().UploadTTLSec), 0)

	err = db.Tx(ctx, s.pool, func(tx pgx.Tx) error {
		quota, err := storage.LockedQuotaState(ctx, tx, viewerID)
		if err != nil {
			return err
		}
		if e := quotaCheck(quota.QuotaBytes, quota.UsedBytes, in.SizeBytes, 0); e != nil {
			return e
		}
		inserted, err := insertInitiatedClip(ctx, tx, clipID, viewerID, in, gameID, gameName, expiresAt)
		if err != nil {
			return err
		}
		if !inserted {
			return errClipIDConflict
		}
		if err := insertInitiateMetadata(ctx, tx, clipID, in.Tags, mentionedIDs); err != nil {
			return err
		}
		return createUploadTicket(ctx, tx, Ticket{
			OwnerID:       viewerID,
			TargetID:      clipID,
			StorageKey:    uploadKey,
			ContentType:   in.ContentType,
			ExpectedBytes: in.SizeBytes,
			ExpiresAt:     expiresAt,
		})
	})
	if err != nil {
		s.cleanupFailedInitiate(ctx, clipID, uploadKey)
		if errors.Is(err, errClipIDConflict) {
			return nil, httpx.Conflict("Clip upload already exists").WithCode("clip_id_conflict")
		}
		return nil, err
	}
	// The low-latency wake is coupled to a successful commit; the worker's
	// reconciliation covers a wake lost to a crash.
	s.WakeExpiry()
	s.hub.PublishUpsert(ctx, viewerID, clipID)
	return &InitiateResult{ClipID: clipID, ChunkSizeBytes: storage.UploadPartSize, ExpiresAt: expiresAt}, nil
}

func insertInitiatedClip(ctx context.Context, tx pgx.Tx, clipID, viewerID string, in *Initiate, gameID, gameName *string, expiresAt time.Time) (bool, error) {
	mediaKind := clips.MediaVideo
	if in.IsImage() {
		mediaKind = clips.MediaImage
	}
	// The media run applies the kept source range when it derives the cut.
	// A range resolved against the client's duration is stored clamped (or
	// not at all when it covers the whole clip); without a duration it is
	// stored as sent.
	trimStart, trimEnd := in.TrimStartMs, in.TrimEndMs
	if in.TrimStartMs != nil && in.TrimEndMs != nil && in.DurationMs != nil {
		resolved := clips.ResolveTrimRange(*in.TrimStartMs, *in.TrimEndMs, *in.DurationMs)
		if resolved.Kind == clips.TrimPartial {
			trimStart, trimEnd = &resolved.StartMs, &resolved.EndMs
		} else {
			trimStart, trimEnd = nil, nil
		}
	}
	var id string
	err := tx.QueryRow(ctx,
		`insert into clip (id, media_kind, author_id, title, description, game, game_id, privacy,
			source_content_type, source_size_bytes, width, height, duration_ms,
			trim_start_ms, trim_end_ms, status, upload_cleanup_at)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, 'pending', $16)
		 on conflict do nothing
		 returning id`,
		clipID, mediaKind, viewerID, in.Title, in.Description, gameName, gameID, in.Privacy,
		// Client-probed hints keep the placeholder's media shape while
		// processing; processing overwrites them.
		in.ContentType, in.SizeBytes, in.Width, in.Height, in.DurationMs,
		trimStart, trimEnd, expiresAt,
	).Scan(&id)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert clip: %w", err)
	}
	return true, nil
}

func insertInitiateMetadata(ctx context.Context, tx pgx.Tx, clipID string, rawTags, mentionedIDs []string) error {
	if len(mentionedIDs) > 0 {
		if _, err := tx.Exec(ctx,
			`insert into clip_mention (clip_id, mentioned_user_id) select $1, unnest($2::uuid[])`,
			clipID, mentionedIDs,
		); err != nil {
			return fmt.Errorf("insert clip mentions: %w", err)
		}
	}
	if tags := clips.NormalizeTags(rawTags); len(tags) > 0 {
		if _, err := tx.Exec(ctx,
			`insert into clip_tag (clip_id, tag) select $1, unnest($2::text[])`,
			clipID, tags,
		); err != nil {
			return fmt.Errorf("insert clip tags: %w", err)
		}
	}
	return nil
}

// cleanupFailedInitiate records the deletion of the staged key a failed
// initiate may have left. Nothing points at it, so the intent runs once due.
// A failure here is only logged: the initiate already failed.
func (s *Service) cleanupFailedInitiate(ctx context.Context, clipID, uploadKey string) {
	err := s.storage.EnqueueDeletions(context.WithoutCancel(ctx), []storage.DeletionInput{
		storage.StagedUploadDeletionIntent(uploadKey, "clip initiation failed",
			storage.DeletionSource{Type: "clip-initiate", ID: clipID}),
	})
	if err != nil {
		s.log.Warn("could not compensate the upload key after a failed initiate", "clip", clipID, "err", err)
	}
}

// ResolveMentionIDs dedupes raw mention ids, drops the author's own and ids
// of users that do not exist, in one query.
func ResolveMentionIDs(ctx context.Context, q db.Querier, rawIDs []string, authorID string) ([]string, error) {
	seen := make(map[string]bool, len(rawIDs))
	deduped := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		if id == authorID || seen[id] {
			continue
		}
		seen[id] = true
		deduped = append(deduped, id)
	}
	if len(deduped) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `select id from "user" where id = any($1::uuid[])`, deduped)
	if err != nil {
		return nil, fmt.Errorf("resolve mentions: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("resolve mentions: %w", err)
	}
	return ids, nil
}
