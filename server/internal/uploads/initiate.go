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

const (
	clipDimensionMax = 32_768
	maxSafeInteger   = 1<<53 - 1
)

// InitiateRequest names the fields directly so JSON type errors report
// wire paths like "title" rather than an embedded Go struct name.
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

// newClip is a validated createClip body.
type newClip struct {
	// ClientClipID is the lowercased client id, or "" for a server id.
	ClientClipID string
	ContentType  string
	MediaKind    string
	SizeBytes    int64
	clips.Metadata
	Width       *int64
	Height      *int64
	DurationMs  *int64
	TrimStartMs *int64
	TrimEndMs   *int64
}

// Check screenshot limits and trims only after all fields are valid.
func (r *InitiateRequest) validate(limits config.UploadLimits) (*newClip, error) {
	v := httpx.NewValidator("request body")
	out := &newClip{MediaKind: clips.MediaVideo}
	if r.ClientClipID.Set && v.Check(!r.ClientClipID.Null && httpx.IsUUID(r.ClientClipID.Value), "clientClipId", "Expected a UUID") {
		out.ClientClipID = strings.ToLower(r.ClientClipID.Value)
	}
	switch {
	case !r.ContentType.Set || r.ContentType.Null:
		v.Add("contentType", "Required")
	case media.SourceExtension(r.ContentType.Value) == "":
		v.Add("contentType", "Must be one of: video/mp4, image/jpeg, image/png, image/webp")
	default:
		out.ContentType = r.ContentType.Value
		if strings.HasPrefix(out.ContentType, "image/") {
			out.MediaKind = clips.MediaImage
		}
	}

	switch {
	case !r.SizeBytes.Set || r.SizeBytes.Null:
		v.Add("sizeBytes", "Required")
	case r.SizeBytes.Value < 1 || r.SizeBytes.Value > maxSafeInteger:
		v.Add("sizeBytes", fmt.Sprintf("Must be between 1 and %d", int64(maxSafeInteger)))
	default:
		out.SizeBytes = r.SizeBytes.Value
	}

	metadata := clips.MetadataInput{
		Title: r.Title, Description: r.Description, GameID: r.GameID, Privacy: r.Privacy,
		MentionedUserIDs: r.MentionedUserIDs, Tags: r.Tags,
	}
	out.Metadata = metadata.Validate(v, true)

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
		return value.Ptr()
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

func refineInitiate(v *httpx.Validator, in *newClip, limits config.UploadLimits) {
	if in.MediaKind == clips.MediaImage {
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
	// Store a clamped partial trim. A full-range request needs no cut.
	resolved := clips.ResolveTrimRange(*in.TrimStartMs, *in.TrimEndMs, *in.DurationMs)
	switch resolved.Kind {
	case clips.TrimInvalid:
		v.Add("trimEndMs", resolved.Reason)
	case clips.TrimPartial:
		in.TrimStartMs, in.TrimEndMs = &resolved.StartMs, &resolved.EndMs
	case clips.TrimFull:
		in.TrimStartMs, in.TrimEndMs = nil, nil
	}
}

// InitiateResult is the created clip and its upload ticket.
type InitiateResult struct {
	ClipID string `json:"clipId"`
	Ticket struct {
		ChunkSizeBytes int64      `json:"chunkSizeBytes"`
		ExpiresAt      httpx.Time `json:"expiresAt"`
	} `json:"ticket"`
}

// Initiate creates a pending clip with its upload ticket for viewerID,
// reserving the declared size against the user's quota.
func (s *Service) Initiate(ctx context.Context, viewerID string, request *InitiateRequest) (*InitiateResult, error) {
	in, err := request.validate(s.deps.Config.UploadLimits())
	if err != nil {
		return nil, err
	}
	clipID := in.ClientClipID
	if clipID == "" {
		clipID = httpx.NewUUID()
	}
	uploadKey := "uploads/" + clipID + "/" + httpx.NewUUID() + "/source" + media.SourceExtension(in.ContentType)

	if s.deps.Deletions != nil {
		done := s.deps.Deletions.BeginActivity(viewerID)
		if done == nil {
			return nil, httpx.Conflict("Account deletion is in progress").WithCode("account_deletion_in_progress")
		}
		defer done()
	}
	var result *InitiateResult
	err = s.deps.Activity.Exclusive(clipID, func() error {
		var err error
		result, err = s.initiate(ctx, viewerID, in, clipID, uploadKey)
		return err
	})
	return result, err
}

func (s *Service) initiate(ctx context.Context, viewerID string, in *newClip, clipID, uploadKey string) (*InitiateResult, error) {
	gameName, err := in.GameName(ctx, s.deps.Games)
	if err != nil {
		return nil, err
	}

	// The ticket's expiry is whole seconds, as the wire promises.
	expiresAt := time.Unix(time.Now().Unix()+int64(s.deps.Config.Limits().UploadTTLSec), 0)

	var existingResult *InitiateResult
	err = db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		quota, err := storage.LockedQuotaState(ctx, tx, viewerID)
		if err != nil {
			return err
		}
		if e := quotaCheck(quota.QuotaBytes, quota.UsedBytes, in.SizeBytes, 0); e != nil {
			return e
		}
		if err := insertInitiatedClip(ctx, tx, clipID, viewerID, in, gameName, expiresAt); err != nil {
			// Idempotent retry: if the same user already initiated this
			// clientClipId with identical size & content type and still has an
			// open unexpired ticket, return that existing ticket instead of 409.
			if httpErr, ok := errors.AsType[*httpx.Error](err); ok && httpErr.Code == "clip_id_conflict" && in.ClientClipID != "" {
				var existingExpiry time.Time
				var existingBytes int64
				var existingType string
				var usedAt *time.Time
				qErr := tx.QueryRow(ctx, `
					select t.expires_at, t.expected_bytes, t.content_type, t.used_at
					from upload_ticket t
					join clip c on c.id = t.target_id
					where t.target_id = $1 and t.owner_id = $2 and c.status = 'pending'
					limit 1`, clipID, viewerID).Scan(&existingExpiry, &existingBytes, &existingType, &usedAt)
				if qErr == nil && usedAt == nil && existingExpiry.After(time.Now()) &&
					existingBytes == in.SizeBytes && existingType == in.ContentType {
					res := &InitiateResult{ClipID: clipID}
					res.Ticket.ChunkSizeBytes = storage.UploadPartSize
					res.Ticket.ExpiresAt = httpx.Time(existingExpiry)
					existingResult = res
					return nil
				}
			}
			return err
		}
		if err := in.InsertRelations(ctx, tx, clipID, viewerID); err != nil {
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
		return nil, err
	}
	if existingResult != nil {
		return existingResult, nil
	}
	// The low-latency wake is coupled to a successful commit; the worker's
	// reconciliation covers a wake lost to a crash.
	s.WakeExpiry()
	s.deps.Hub.PublishUpsert(ctx, viewerID, clipID)
	result := &InitiateResult{ClipID: clipID}
	result.Ticket.ChunkSizeBytes = storage.UploadPartSize
	result.Ticket.ExpiresAt = httpx.Time(expiresAt)
	return result, nil
}

func insertInitiatedClip(ctx context.Context, tx pgx.Tx, clipID, viewerID string, in *newClip, gameName *string, expiresAt time.Time) error {
	tag, err := tx.Exec(ctx,
		`insert into clip (id, media_kind, author_id, title, description, game, game_id, privacy,
			source_content_type, source_size_bytes, width, height, duration_ms,
			trim_start_ms, trim_end_ms, status, upload_cleanup_at)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, 'pending', $16)
		 on conflict do nothing`,
		clipID, in.MediaKind, viewerID, in.Title, in.Description, gameName, in.GameID, in.Privacy,
		// Client-probed hints keep the placeholder's media shape while
		// processing; processing overwrites them.
		in.ContentType, in.SizeBytes, in.Width, in.Height, in.DurationMs,
		in.TrimStartMs, in.TrimEndMs, expiresAt,
	)
	if err != nil {
		return fmt.Errorf("insert clip: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return httpx.Conflict("Clip upload already exists").WithCode("clip_id_conflict")
	}
	return nil
}

// cleanupFailedInitiate records the deletion of the staged key a failed
// initiate may have left. Nothing points at it, so the intent runs once due.
// A failure here is only logged: the initiate already failed.
func (s *Service) cleanupFailedInitiate(ctx context.Context, clipID, uploadKey string) {
	err := s.deps.Storage.EnqueueDeletions(context.WithoutCancel(ctx), []storage.DeletionInput{
		storage.StagedUploadDeletionIntent(uploadKey, "clip initiation failed",
			storage.DeletionSource{Type: "clip-initiate", ID: clipID}),
	})
	if err != nil {
		s.deps.Logger.Warn("could not compensate the upload key after a failed initiate", "clip", clipID, "err", err)
	}
}
