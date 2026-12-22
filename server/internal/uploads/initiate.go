package uploads

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
)

const (
	clipDimensionMax = 32_768
	maxSafeInteger   = 1<<53 - 1
)

var dedupKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)

// InitiateRequest names the fields directly so JSON type errors report
// wire paths like "title" rather than an embedded Go struct name.
type InitiateRequest struct {
	PreviewJPEG      httpx.Optional[string]   `json:"previewJpeg"`
	ClientClipID     httpx.Optional[string]   `json:"clientClipId"`
	DedupKey         httpx.Optional[string]   `json:"dedupKey"`
	DeferRenditions  httpx.Optional[bool]     `json:"deferRenditions"`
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

// InitiateOptions carries auth-derived constraints for Initiate.
type InitiateOptions struct {
	// PrivateOnly enforces private-draft uploads for upload_draft tokens:
	// omitted privacy defaults to private and any other value is rejected.
	// Untrimmed videos stay source-only until the first trim or share.
	PrivateOnly bool
}

// newClip is a validated createClip body.
type newClip struct {
	PreviewJPEG []byte
	// ClientClipID is the lowercased client id, or "" for a server id.
	ClientClipID    string
	DedupKey        string
	DeferRenditions bool
	ContentType     string
	MediaKind       string
	SizeBytes       int64
	clips.Metadata
	Width       *int64
	Height      *int64
	DurationMs  *int64
	TrimStartMs *int64
	TrimEndMs   *int64
}

// Only retain pixels. Limit dimensions before decoding and strip metadata
// and any trailing bytes before this image can be served to a browser.
func uploadPreview(encoded string) []byte {
	const limit = 24 * 1024
	if len(encoded) > base64.StdEncoding.EncodedLen(limit) {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 320 || cfg.Height > 320 {
		return nil
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	var b bytes.Buffer
	if jpeg.Encode(&b, img, nil) != nil || b.Len() > limit {
		return nil
	}
	return b.Bytes()
}

// Check screenshot limits and trims only after all fields are valid.
func (r *InitiateRequest) validate(limits config.UploadLimits, opts InitiateOptions) (*newClip, error) {
	v := httpx.NewValidator("request body")
	out := &newClip{MediaKind: clips.MediaVideo}
	if r.PreviewJPEG.Set {
		out.PreviewJPEG = uploadPreview(r.PreviewJPEG.Value)
		v.Check(out.PreviewJPEG != nil, "previewJpeg", "Expected a base64 JPEG up to 320 × 320 pixels and 24 KiB")
	}
	if r.ClientClipID.Set && v.Check(!r.ClientClipID.Null && httpx.IsUUID(r.ClientClipID.Value), "clientClipId", "Expected a UUID") {
		out.ClientClipID = strings.ToLower(r.ClientClipID.Value)
	}
	if r.DedupKey.Set {
		switch {
		case r.DedupKey.Null:
			v.Add("dedupKey", "Expected string")
		case !dedupKeyPattern.MatchString(r.DedupKey.Value):
			v.Add("dedupKey", "Must be 1 to 128 characters matching [A-Za-z0-9._:/-]")
		default:
			out.DedupKey = r.DedupKey.Value
		}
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
	if opts.PrivateOnly {
		if !r.Privacy.Set {
			out.Privacy = new(clips.PrivacyPrivate)
		} else if out.Privacy == nil || *out.Privacy != clips.PrivacyPrivate {
			return nil, httpx.NewError(http.StatusForbidden, "upload_scope_private_only", "Device tokens with upload_draft scope may only upload private clips")
		}
	}
	refineInitiate(v, out, limits)
	eligible := out.MediaKind == clips.MediaVideo && out.TrimStartMs == nil &&
		out.Privacy != nil && *out.Privacy == clips.PrivacyPrivate
	if r.DeferRenditions.Null {
		v.Add("deferRenditions", "Expected boolean")
	} else if r.DeferRenditions.Value && !eligible {
		v.Add("deferRenditions", "Only untrimmed private videos can defer renditions")
	}
	out.DeferRenditions = eligible && (opts.PrivateOnly || r.DeferRenditions.Value)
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

// InitiateTicket is the UploadTicket schema returned by createClip.
type InitiateTicket struct {
	ChunkSizeBytes int64      `json:"chunkSizeBytes"`
	ExpiresAt      httpx.Time `json:"expiresAt"`
	UploadedParts  []int64    `json:"uploadedParts"`
}

// InitiateResult is the created or deduplicated clip and its upload ticket.
type InitiateResult struct {
	ClipID string          `json:"clipId"`
	Status string          `json:"status"`
	Ticket *InitiateTicket `json:"ticket"`
	Reused bool            `json:"-"`
}

var errDedupConflictRace = errors.New("upload dedup key inserted concurrently")

// Initiate creates a pending clip with its upload ticket for viewerID,
// reserving the declared size against the user's quota. When request.DedupKey
// matches an existing active clip of viewerID, Initiate returns it with
// Reused=true for idempotent resume or dedup.
func (s *Service) Initiate(ctx context.Context, viewerID string, request *InitiateRequest, opts ...InitiateOptions) (*InitiateResult, error) {
	var opt InitiateOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	in, err := request.validate(s.deps.Config.UploadLimits(), opt)
	if err != nil {
		return nil, err
	}

	if s.deps.Deletions != nil {
		done := s.deps.Deletions.BeginActivity(viewerID)
		if done == nil {
			return nil, httpx.Conflict("Account deletion is in progress").WithCode("account_deletion_in_progress")
		}
		defer done()
	}

	for attempt := 0; attempt < 2; attempt++ {
		if in.DedupKey != "" {
			reused, err := s.resolveDedup(ctx, viewerID, in)
			if err != nil {
				return nil, err
			}
			if reused != nil {
				return reused, nil
			}
		}

		clipID := in.ClientClipID
		if clipID == "" {
			clipID = httpx.NewUUID()
		}
		uploadKey := "uploads/" + clipID + "/" + httpx.NewUUID() + "/source" + media.SourceExtension(in.ContentType)

		var result *InitiateResult
		err = s.deps.Activity.Exclusive(clipID, func() error {
			var err error
			result, err = s.initiate(ctx, viewerID, in, clipID, uploadKey)
			return err
		})
		if errors.Is(err, errDedupConflictRace) && attempt == 0 {
			continue
		}
		return result, err
	}
	return nil, httpx.Conflict("Upload is already being initiated").WithCode("dedup_key_conflict")
}

type dedupRow struct {
	ID               string
	Status           string
	UploadCleanupAt  *time.Time
	DedupContentType string
	DedupSizeBytes   int64
}

func (s *Service) findDedupRow(ctx context.Context, viewerID, dedupKey string) (*dedupRow, error) {
	var row dedupRow
	err := s.deps.Pool.QueryRow(ctx,
		`select id, status, upload_cleanup_at, upload_dedup_content_type, upload_dedup_size_bytes
		 from clip
		 where author_id = $1 and upload_dedup_key = $2 and status in ('pending', 'processing', 'ready')
		 limit 1`,
		viewerID, dedupKey,
	).Scan(&row.ID, &row.Status, &row.UploadCleanupAt, &row.DedupContentType, &row.DedupSizeBytes)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("select upload dedup clip: %w", err)
	}
	return &row, nil
}

// resolveDedup checks whether viewerID already has an active clip with
// in.DedupKey. It returns a reusable result, an error on payload mismatch, or
// nil when no active clip exists (including after cleaning up an expired
// pending upload inline).
func (s *Service) resolveDedup(ctx context.Context, viewerID string, in *newClip) (*InitiateResult, error) {
	row, err := s.findDedupRow(ctx, viewerID, in.DedupKey)
	if err != nil || row == nil {
		return nil, err
	}
	if row.DedupContentType != in.ContentType || row.DedupSizeBytes != in.SizeBytes {
		return nil, httpx.Conflict("A different upload already uses this dedupKey").WithCode("dedup_key_conflict")
	}
	if row.Status != clips.StatusPending {
		return &InitiateResult{ClipID: row.ID, Status: row.Status, Ticket: nil, Reused: true}, nil
	}

	var result *InitiateResult
	err = s.deps.Activity.Exclusive(row.ID, func() error {
		var status string
		var cleanupAt *time.Time
		err := s.deps.Pool.QueryRow(ctx,
			`select status, upload_cleanup_at from clip where id = $1 and author_id = $2`,
			row.ID, viewerID,
		).Scan(&status, &cleanupAt)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("re-read dedup clip: %w", err)
		}
		switch status {
		case clips.StatusFailed:
			return nil
		case clips.StatusProcessing, clips.StatusReady:
			result = &InitiateResult{ClipID: row.ID, Status: status, Ticket: nil, Reused: true}
			return nil
		}

		now := time.Now()
		ticket, err := SelectVideoTicket(ctx, s.deps.Pool, row.ID, viewerID)
		if err != nil {
			return err
		}
		if ticket != nil && ticket.UsedAt != nil {
			if cleanupAt != nil && cleanupAt.After(now) {
				result = &InitiateResult{ClipID: row.ID, Status: clips.StatusPending, Ticket: nil, Reused: true}
				return nil
			}
			_, err = s.deleteClipRow(ctx, row.ID, nil)
			return err
		}
		if ticket != nil {
			staged, exists, err := statObject(s.deps.Storage.Clips, ticket.StorageKey)
			if err != nil {
				return err
			}
			if exists && ticket.matches(staged) {
				adopted, err := s.adoptUpload(ctx, ticket.ID, s.deps.Config.Limits().UploadTTLSec, expectCleanupAt(cleanupAt))
				if err != nil {
					return err
				}
				if adopted {
					result = &InitiateResult{ClipID: row.ID, Status: clips.StatusPending, Ticket: nil, Reused: true}
					return nil
				}
			}
			if ticket.acceptsBytes(now) {
				parts, err := s.deps.Storage.Clips.ListUploadedParts(ticket.StorageKey, storage.UploadPartSize, ticket.ExpectedBytes)
				if err != nil {
					return fmt.Errorf("list uploaded parts: %w", err)
				}
				result = &InitiateResult{
					ClipID: row.ID,
					Status: clips.StatusPending,
					Ticket: &InitiateTicket{
						ChunkSizeBytes: storage.UploadPartSize,
						ExpiresAt:      httpx.Time(ticket.ExpiresAt),
						UploadedParts:  parts,
					},
					Reused: true,
				}
				return nil
			}
		}
		_, err = s.deleteClipRow(ctx, row.ID, nil)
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

	err = db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		quota, err := storage.LockedQuotaState(ctx, tx, viewerID, s.deps.Config.Limits().DefaultStorageQuotaBytes)
		if err != nil {
			return err
		}
		if e := quotaCheck(quota.QuotaBytes, quota.UsedBytes, in.SizeBytes, 0); e != nil {
			return e
		}
		if err := insertInitiatedClip(ctx, tx, clipID, viewerID, in, gameName, expiresAt); err != nil {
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
		}, in.PreviewJPEG)
	})
	if err != nil {
		// Idempotent retry: if the same user already initiated this
		// clientClipId with identical size & content type and still has an
		// open unexpired ticket, return that existing ticket instead of 409.
		if httpErr, ok := errors.AsType[*httpx.Error](err); ok && httpErr.Code == "clip_id_conflict" && in.ClientClipID != "" {
			var t Ticket
			qErr := s.deps.Pool.QueryRow(ctx, `
				select t.id, t.owner_id, t.target_id, t.storage_key, t.content_type, t.expected_bytes, t.expires_at, t.used_at
				from upload_ticket t
				join clip c on c.id = t.target_id
				where t.target_id = $1 and t.owner_id = $2 and c.status = 'pending'
				limit 1`, clipID, viewerID).Scan(t.scanTargets()...)
			if qErr == nil && t.UsedAt == nil && t.ExpiresAt.After(time.Now()) &&
				t.ExpectedBytes == in.SizeBytes && t.ContentType == in.ContentType {
				parts, err := s.deps.Storage.Clips.ListUploadedParts(t.StorageKey, storage.UploadPartSize, t.ExpectedBytes)
				if err != nil {
					return nil, fmt.Errorf("list uploaded parts: %w", err)
				}
				return &InitiateResult{
					ClipID: clipID,
					Status: clips.StatusPending,
					Ticket: &InitiateTicket{
						ChunkSizeBytes: storage.UploadPartSize,
						ExpiresAt:      httpx.Time(t.ExpiresAt),
						UploadedParts:  parts,
					},
					Reused: true,
				}, nil
			}
		}
		s.cleanupFailedInitiate(ctx, clipID, uploadKey)
		return nil, err
	}
	// The low-latency wake is coupled to a successful commit; the worker's
	// reconciliation covers a wake lost to a crash.
	s.WakeExpiry()
	s.deps.Hub.PublishUpsert(ctx, viewerID, clipID)
	return &InitiateResult{
		ClipID: clipID,
		Status: clips.StatusPending,
		Ticket: &InitiateTicket{
			ChunkSizeBytes: storage.UploadPartSize,
			ExpiresAt:      httpx.Time(expiresAt),
			UploadedParts:  []int64{},
		},
	}, nil
}

func insertInitiatedClip(ctx context.Context, tx pgx.Tx, clipID, viewerID string, in *newClip, gameName *string, expiresAt time.Time) error {
	var dedupKey, dedupContentType *string
	var dedupSizeBytes *int64
	if in.DedupKey != "" {
		dedupKey = &in.DedupKey
		dedupContentType = &in.ContentType
		dedupSizeBytes = &in.SizeBytes
	}
	_, err := tx.Exec(ctx,
		`insert into clip (id, media_kind, author_id, title, description, game, game_id, privacy,
			source_content_type, source_size_bytes, width, height, duration_ms,
			trim_start_ms, trim_end_ms, status, upload_cleanup_at,
			upload_dedup_key, upload_dedup_content_type, upload_dedup_size_bytes, defer_renditions, game_key)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, 'pending', $16, $17, $18, $19, $20, $21)`,
		clipID, in.MediaKind, viewerID, in.Title, in.Description, gameName, in.GameID, in.Privacy,
		// Client-probed hints keep the placeholder's media shape while
		// processing; processing overwrites them.
		in.ContentType, in.SizeBytes, in.Width, in.Height, in.DurationMs,
		in.TrimStartMs, in.TrimEndMs, expiresAt,
		dedupKey, dedupContentType, dedupSizeBytes, in.DeferRenditions, games.NameKey(gameName),
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "clip_author_upload_dedup_idx" {
				return errDedupConflictRace
			}
			return httpx.Conflict("Clip upload already exists").WithCode("clip_id_conflict")
		}
		return fmt.Errorf("insert clip: %w", err)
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
